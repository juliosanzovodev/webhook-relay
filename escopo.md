# Escopo da etapa 3

## Objetivo

Entregar por HTTP os eventos publicados aos destinos inscritos, com fila persistida, tentativas automáticas e histórico consultável.

## Comportamento esperado

- Ao criar um evento, criar uma entrega para cada destino inscrito no tipo, na mesma transação.
- Repetir a publicação do mesmo ID não cria entregas duplicadas.
- Workers concorrentes não processam a mesma entrega simultaneamente; leases expirados podem ser recuperados.
- Registrar cada tentativa; respostas 2xx concluem, e falhas são reagendadas com limite de tentativas.
- Enviar ID estável e assinatura HMAC para o consumidor validar origem e deduplicar.
- Bloquear endereços não públicos no momento da conexão e não seguir redirecionamentos.
- Consultar entregas e tentativas pela API autenticada.

## Fora do escopo

- Interface web, reenvio manual, pausa de destino e múltiplas organizações.
- Garantia de ordem ou de entrega exatamente uma vez. O contrato é pelo menos uma vez.

## Riscos prioritários

- Perder entregas entre a gravação do evento e a fila.
- Reentregar após queda do worker ou resposta HTTP perdida.
- SSRF, mudança de DNS, redirecionamentos e segredos em logs.
- Corrida entre workers e efeitos colaterais duplicados no consumidor.
