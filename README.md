# Webhook Relay

> Publique eventos uma vez. Entregue a cada destino com visibilidade sobre o que aconteceu.

![Status: em desenvolvimento](https://img.shields.io/badge/status-em%20desenvolvimento-8A63D2?style=for-the-badge)
![Go](https://img.shields.io/badge/Go-1.27-00ADD8?style=for-the-badge&logo=go&logoColor=white)
![PostgreSQL](https://img.shields.io/badge/PostgreSQL-17-4169E1?style=for-the-badge&logo=postgresql&logoColor=white)

**Webhook Relay** é um projeto de plataforma para distribuição confiável de webhooks. A ideia é receber eventos de uma aplicação, armazená-los e entregá-los aos endpoints inscritos, com tentativas automáticas, histórico e ferramentas para investigar falhas.

> **Estado atual:** a API publica eventos, cadastra destinos e consulta entregas. O worker envia webhooks com tentativas automáticas. O painel e o reenvio manual ainda não foram implementados.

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
docker compose up -d --build worker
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

A resposta `201 Created` contém o ID do destino e um `signing_secret` exibido **somente nessa resposta**. Guarde o segredo para validar os webhooks recebidos; consultas posteriores não o retornam. Destinos criados antes desta etapa receberam um segredo na migração: use `POST /endpoints/{id}/rotate-secret` para gerar e receber um novo segredo. A rotação vale para novas reservas do worker; uma tentativa já iniciada ainda pode chegar com a assinatura anterior. Consulte um destino com `GET /endpoints/{id}`. Para listar, use `GET /endpoints?limit=20&offset=0`; a resposta é um array, ordenado dos mais recentes para os mais antigos. O limite padrão é 20 e o máximo é 100. A lista de tipos deve ter entre 1 e 32 valores únicos, com o mesmo formato aceito na publicação de eventos. A URL precisa usar HTTPS, sem credenciais ou fragmento.

O cadastro não envia requisições. O worker resolve o destino a cada tentativa, rejeita endereços não públicos, fixa o IP validado na conexão, valida o certificado TLS e não segue redirecionamentos nem usa proxies de ambiente. Por isso, uma URL como `https://localhost` pode ser cadastrada, mas sua entrega será recusada.

## Entregas

Ao criar um evento, a API cria uma entrega para cada destino inscrito no tipo, na mesma transação. Consulte a fila com `GET /deliveries?limit=20&offset=0` e o histórico de uma entrega com `GET /deliveries/{id}`. Ambas as rotas exigem o token da API. A primeira tentativa começa assim que o worker encontra a entrega. Respostas HTTP `2xx` concluem a entrega; erros de rede, timeout e outros códigos são tentados novamente após 2, 4, 8 e 16 segundos, até o máximo de cinco tentativas. Depois, a entrega fica como `failed`.

O corpo enviado contém `id`, `type` e `data`. Os cabeçalhos `X-Webhook-Event-ID` e `X-Webhook-Delivery-ID` identificam o evento e a entrega. `X-Webhook-Timestamp` traz o horário Unix em segundos, e `X-Webhook-Signature` contém `sha256=<hex HMAC-SHA256>`. Para verificar, calcule HMAC-SHA256 com o `signing_secret` sobre os bytes `timestamp + "." + corpo HTTP bruto`; compare em tempo constante e rejeite timestamps antigos. O consumidor deve deduplicar pelo ID do evento, pois um timeout ou queda pode causar nova entrega mesmo após ele ter processado a primeira.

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
| Worker em Go | Reservar entregas, enviar requisições HTTPS e reagendar falhas |
| Painel web | Consultar histórico, investigar erros e solicitar reenvios |

A primeira versão deve rodar localmente com Docker Compose. As escolhas de infraestrutura poderão evoluir conforme o projeto ganhar uso e requisitos concretos.

## Roadmap

- [x] **Fundação inicial:** estrutura do projeto, Docker Compose, esquema inicial e documentação de execução.
- [x] **Eventos:** publicação e consulta com validação, token local e proteção contra publicação duplicada.
- [x] **Evolução do banco:** migrações versionadas aplicadas na inicialização.
- [x] **Destinos:** cadastro de endpoints e inscrição por tipo de evento.
- [x] **Entregas:** worker, timeout, tentativas automáticas e limite de reenvios.
- [x] **Segurança inicial:** assinatura HMAC, segredo por destino e bloqueio de IPs não públicos no envio.
- [x] **Gestão inicial de segredos:** rotação autenticada por destino.
- [ ] **Operação:** consulta de entregas, reenvio manual, logs e métricas.
- [ ] **Interface:** painel simples para acompanhar eventos e falhas.
- [ ] **Publicação:** testes dos fluxos críticos, CI e guia de deploy.

## Acompanhe o desenvolvimento

Publicação, cadastro e entrega automática estão implementados. Os próximos passos são reenvio manual, pausa de destino e painel de operação.

Ideias, relatos de casos de uso e contribuições são bem-vindos por meio das [issues](https://github.com/juliosanzovodev/webhook-relay/issues).

---

Feito para estudar e demonstrar os problemas reais de integração entre sistemas, com foco em confiabilidade, segurança e clareza operacional.
