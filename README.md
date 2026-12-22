# Webhook Relay

> Publique eventos uma vez. Entregue a cada destino com visibilidade sobre o que aconteceu.

![Status: em planejamento](https://img.shields.io/badge/status-em%20planejamento-8A63D2?style=for-the-badge)
![Go: planejado](https://img.shields.io/badge/Go-planejado-00ADD8?style=for-the-badge&logo=go&logoColor=white)
![PostgreSQL: planejado](https://img.shields.io/badge/PostgreSQL-planejado-4169E1?style=for-the-badge&logo=postgresql&logoColor=white)

**Webhook Relay** é um projeto de plataforma para distribuição confiável de webhooks. A ideia é receber eventos de uma aplicação, armazená-los e entregá-los aos endpoints inscritos, com tentativas automáticas, histórico e ferramentas para investigar falhas.

> **Estado atual:** este repositório está no início. O README descreve a visão e o plano do produto; API, worker e painel ainda não foram implementados.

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

## Exemplo de uso planejado

Uma aplicação publicaria um evento como este:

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

O formato acima **ilustra a intenção da API** e poderá mudar durante a implementação. A entrega ao destino incluirá um identificador estável do evento para permitir que o consumidor trate duplicações.

## Princípios de entrega

- **Pelo menos uma vez:** novas tentativas podem produzir entregas repetidas. O consumidor deve processar o ID do evento de forma idempotente.
- **Falhas visíveis:** cada tentativa terá status, horário e motivo da falha quando disponível.
- **Sem promessa de ordem:** consumidores não devem depender da ordem em que eventos distintos chegam.
- **Isolamento entre destinos:** a falha de um endpoint não deve impedir entregas a outros.

## Arquitetura prevista

| Componente | Responsabilidade |
| --- | --- |
| API em Go | Receber eventos e gerenciar endpoints e entregas |
| PostgreSQL | Guardar eventos, inscrições, entregas e tentativas |
| Worker em Go | Buscar entregas pendentes, enviar requisições e reagendar falhas |
| Painel web | Consultar histórico, investigar erros e solicitar reenvios |

A primeira versão deve rodar localmente com Docker Compose. As escolhas de infraestrutura poderão evoluir conforme o projeto ganhar uso e requisitos concretos.

## Roadmap

- [ ] **Fundação:** estrutura do projeto, configuração local, migrações e documentação de execução.
- [ ] **Eventos:** endpoint de publicação com validação, autenticação e proteção contra publicação duplicada.
- [ ] **Destinos:** cadastro de endpoints e inscrição por tipo de evento.
- [ ] **Entregas:** worker, timeout, tentativas automáticas e limite de reenvios.
- [ ] **Segurança:** assinatura HMAC, gestão de segredos e restrições para URLs de destino.
- [ ] **Operação:** consulta de entregas, reenvio manual, logs e métricas.
- [ ] **Interface:** painel simples para acompanhar eventos e falhas.
- [ ] **Publicação:** testes dos fluxos críticos, CI e guia de deploy.

## Acompanhe o desenvolvimento

O projeto está sendo construído em etapas. O primeiro marco funcional será **publicar e consultar eventos persistidos no PostgreSQL**; depois virá a entrega HTTP aos destinos.

Ideias, relatos de casos de uso e contribuições são bem-vindos por meio das [issues](https://github.com/juliosanzovodev/webhook-relay/issues).

---

Feito para estudar e demonstrar os problemas reais de integração entre sistemas, com foco em confiabilidade, segurança e clareza operacional.
