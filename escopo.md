# Escopo da etapa 2

## Objetivo

Permitir cadastrar e consultar destinos de webhook com inscrições por tipo de evento. Esta etapa apenas armazena a configuração; a entrega HTTP dos eventos será implementada depois.

## Comportamento esperado

- Aplicar migrações versionadas tanto em um banco novo quanto no volume PostgreSQL já criado pela etapa 1, preservando os eventos existentes.
- Cadastrar um destino com URL HTTPS e uma lista não vazia de tipos de evento, sem duplicações.
- Consultar destinos cadastrados e seus tipos inscritos.
- Exigir o token da API nas novas rotas e rejeitar entradas inválidas sem gravar configurações parciais.

## Fora do escopo

- Enviar requisições aos destinos, assinar webhooks, reenviar falhas ou mostrar um painel.
- Resolver DNS ou conectar à URL informada. A verificação contra SSRF deverá acontecer também no momento do envio futuro.

## Riscos prioritários

- O esquema antigo foi carregado por `/docker-entrypoint-initdb.d`, que não executa novamente em volumes existentes.
- URLs são entrada não confiável; a validação de cadastro não substitui a proteção durante a entrega.
- A criação do destino e de suas inscrições precisa ser atômica.
