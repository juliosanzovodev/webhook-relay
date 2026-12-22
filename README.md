# Webhook Relay

> Publique eventos uma vez. Entregue a cada destino com visibilidade sobre o que aconteceu.

![Status: em desenvolvimento](https://img.shields.io/badge/status-em%20desenvolvimento-8A63D2?style=for-the-badge)
![Go](https://img.shields.io/badge/Go-1.27-00ADD8?style=for-the-badge&logo=go&logoColor=white)
![PostgreSQL](https://img.shields.io/badge/PostgreSQL-17-4169E1?style=for-the-badge&logo=postgresql&logoColor=white)

**Webhook Relay** é um projeto de plataforma para distribuição confiável de webhooks. A ideia é receber eventos de uma aplicação, armazená-los e entregá-los aos endpoints inscritos, com tentativas automáticas, histórico e ferramentas para investigar falhas.

> **Estado atual:** a API publica e consulta eventos e permite cadastrar destinos com inscrições por tipo. O worker de entregas e o painel ainda não foram implementados.

## Prévia do fluxo

```mermaid
flowchart LR
    A[Aplicação publica<br/>pedido.criado] --> B[API do Webhook Relay]
    B --> C[(PostgreSQL)]
    C --> D[Worker de entregas]
    D --> E[Estoque ✅]
    D --> F[Notificações ⚠️]
    F --> G[Nova tentativa agendada]
    G --> D
    D --> H[Histórico de tentativas]
```

Imagine uma loja que publica o evento `pedido.criado`. O sistema de estoque e o serviço de notificações estão inscritos nesse tipo de evento. Se um deles estiver indisponível, o outro continua recebendo normalmente; a entrega com falha fica registrada para uma nova tentativa.

## O problema que o projeto resolve

Enviar um `POST` para outra aplicação é simples. Manter essa integração funcionando quando há timeout, indisponibilidade ou respostas inesperadas exige mais cuidado. O Webhook Relay pretende reunir essas responsabilidades em um serviço:

- **Distribuição:** cada endpoint recebe apenas os tipos de evento que escolheu.
- **Persistência:** eventos e entregas ficam registrados antes do envio.
- **Recuperação:** falhas podem gerar novas tentativas e reenvio manual.
- **Segurança:** cada entrega poderá ser assinada para que o destinatário valide sua origem.
- **Diagnóstico:** o histórico mostrará o resultado de cada tentativa.

## Execute localmente

Requisito: Docker com Docker Compose. A API fica disponível somente em `127.0.0.1:8080`.

```bash
printf 'API_TOKEN=%s\n' "$(openssl rand -hex 32)" > .env
docker compose up -d --build api
```

O arquivo `.env` contém o token local e está no `.gitignore`. A API aplica migrações versionadas ao iniciar, tanto em um banco novo quanto no volume já criado anteriormente.

## Publique e consulte um evento

Carregue o token no terminal e publique um evento:

```bash
set -a
. ./.env
set +a

curl -i http://127.0.0.1:8080/events \
  -H "Authorization: Bearer $API_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"id":"evt_123","type":"pedido.criado","data":{"pedido_id":"ped_456","total":89.90}}'
```

A primeira publicação retorna `201 Created`. Para consultar:

```bash
curl -i http://127.0.0.1:8080/events/evt_123 \
  -H "Authorization: Bearer $API_TOKEN"
```

O `GET` retorna `200 OK` com `id`, `type`, `data` e `created_at`. Publicar novamente o mesmo ID e conteúdo retorna `200 OK`, sem criar outro evento. O mesmo ID com conteúdo diferente retorna `409 Conflict`. Dados inválidos retornam `400`, ausência de token válido retorna `401` e evento inexistente retorna `404`.

Para rodar os testes, incluindo a integração com PostgreSQL:

```bash
docker compose --profile test run --rm test
```

Para parar os serviços, use `docker compose down`. O volume do banco permanece para a próxima execução.

## Contrato HTTP atual

Uma aplicação pode publicar um evento como este:

```http
POST /events
Content-Type: application/json
Authorization: Bearer <token>

{
  "id": "evt_123",
  "type": "pedido.criado",
  "data": {
    "pedido_id": "ped_456",
    "total": 89.90
  }
}
```

O campo `data` precisa ser um objeto JSON. Os campos `id` e `type` são obrigatórios. A entrega aos destinos ainda não existe; quando for implementada, incluirá o identificador estável do evento para permitir que o consumidor trate duplicações.

## Cadastre um destino

Use o mesmo token da API para cadastrar uma URL HTTPS e os tipos de evento que ela deverá receber:

```bash
curl -i http://127.0.0.1:8080/endpoints \
  -H "Authorization: Bearer $API_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"url":"https://example.com/webhooks","event_types":["pedido.criado","pedido.cancelado"]}'
```

A resposta `201 Created` contém o ID do destino. Consulte um destino com `GET /endpoints/{id}`. Para listar, use `GET /endpoints?limit=20&offset=0`; a resposta é um array, ordenado dos mais recentes para os mais antigos. O limite padrão é 20 e o máximo é 100. A lista de tipos deve ter entre 1 e 32 valores únicos, com o mesmo formato aceito na publicação de eventos. A URL precisa usar HTTPS, sem credenciais ou fragmento.

O cadastro **não envia requisições**. A proteção contra endereços internos e mudanças de DNS deverá ser feita na etapa de entrega, antes de cada conexão.

## Princípios de entrega

- **Pelo menos uma vez:** novas tentativas podem produzir entregas repetidas. O consumidor deve processar o ID do evento de forma idempotente.
- **Falhas visíveis:** cada tentativa terá status, horário e motivo da falha quando disponível.
- **Sem promessa de ordem:** consumidores não devem depender da ordem em que eventos distintos chegam.
- **Isolamento entre destinos:** a falha de um endpoint não deve impedir entregas a outros.

## Arquitetura prevista

| Componente | Responsabilidade |
| --- | --- |
| API em Go | Receber e consultar eventos; cadastrar e consultar destinos |
| PostgreSQL | Guardar eventos, destinos e inscrições; futuramente, entregas e tentativas |
| Worker em Go | Buscar entregas pendentes, enviar requisições e reagendar falhas |
| Painel web | Consultar histórico, investigar erros e solicitar reenvios |

A primeira versão deve rodar localmente com Docker Compose. As escolhas de infraestrutura poderão evoluir conforme o projeto ganhar uso e requisitos concretos.

## Roadmap

- [x] **Fundação inicial:** estrutura do projeto, Docker Compose, esquema inicial e documentação de execução.
- [x] **Eventos:** publicação e consulta com validação, token local e proteção contra publicação duplicada.
- [x] **Evolução do banco:** migrações versionadas aplicadas na inicialização.
- [x] **Destinos:** cadastro de endpoints e inscrição por tipo de evento.
- [ ] **Entregas:** worker, timeout, tentativas automáticas e limite de reenvios.
- [ ] **Segurança:** assinatura HMAC, gestão de segredos e restrições para URLs de destino.
- [ ] **Operação:** consulta de entregas, reenvio manual, logs e métricas.
- [ ] **Interface:** painel simples para acompanhar eventos e falhas.
- [ ] **Publicação:** testes dos fluxos críticos, CI e guia de deploy.

## Acompanhe o desenvolvimento

Publicação de eventos e cadastro de destinos já estão implementados. O próximo passo é criar o worker que realiza as entregas HTTP.

Ideias, relatos de casos de uso e contribuições são bem-vindos por meio das [issues](https://github.com/juliosanzovodev/webhook-relay/issues).

---

Feito para estudar e demonstrar os problemas reais de integração entre sistemas, com foco em confiabilidade, segurança e clareza operacional.
