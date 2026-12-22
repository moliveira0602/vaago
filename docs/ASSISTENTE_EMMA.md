# Emma — contrato da API do assistente (v1)

**Estado: só contrato. Nada disto está implementado** e nenhuma rota `/assistant` existe no servidor. O objetivo é fixar o desenho agora, para a integração futura não improvisar regras de negócio nem de segurança.

Contrato máquina-legível: [`docs/api/assistant-v1.openapi.json`](api/assistant-v1.openapi.json) (OpenAPI 3.1). É a fonte de verdade; este texto explica as decisões.
Está em JSON, e não em YAML, para ser validado em CI sem dependências (`pnpm test:pwa`).

## Princípios

1. **O backend decide.** Disponibilidade, prazo de cancelamento, limites do plano e conflitos são validados no servidor, na hora de gravar. A Emma nunca é fonte de verdade e nunca grava por conta própria.
2. **Propor, confirmar, gravar.** `POST /booking-proposals` valida e devolve um resumo (não reserva o horário, expira em 5 min). O cliente confirma esse resumo e só então `POST /bookings` grava, revalidando tudo. Se o horário entretanto foi ocupado, responde 409 com alternativas.
3. **Identidade antes de dados.** Sem verificação, a Emma só vê catálogo e disponibilidade. Para ver, cancelar ou reagendar: código SMS ao telemóvel (`/identity/*`), que dá uma sessão de cliente de no máximo 15 min. A resposta ao pedido de código é igual exista ou não uma marcação, para não revelar quem é cliente.
4. **Idempotência.** Toda a escrita exige `Idempotency-Key`. Repetir o pedido (retry, timeout) devolve o resultado original e nunca duplica a marcação.
5. **Escalar.** Reclamações, pagamentos, saúde/alergias e pedidos fora do normal vão para uma pessoa (`POST /handoffs`), com aviso à equipa por push e e-mail.
6. **Mínimo de dados.** As respostas sem sessão de cliente não têm dados de clientes. O resumo do encaminhamento não pode conter categorias especiais de dados.

## Autenticação

| Credencial | Onde vai | Duração | Âmbito |
|---|---|---|---|
| Chave de integração | `Authorization: Bearer vaago_asst_…` | até ser revogada | **uma** barbearia |
| Sessão de cliente | `X-Customer-Session` | ≤ 15 min | só as marcações desse telemóvel |

As chaves guardam-se só como hash, são criadas e revogadas no Superadmin e nunca vão para um browser.

## O que já existe e o que é novo

| Operação | Estado | Reutiliza |
|---|---|---|
| `GET /shop`, `/services`, `/professionals`, `/availability` | reutiliza | `tenants`, `catalog`, `availability` |
| `POST /bookings` | reutiliza | `bookings.Service.CreateBooking` (+ `Accept` quando há aprovação) |
| `POST /bookings/{id}/cancel`, `/reschedule` | reutiliza | `CancelPublicBooking`, `ReschedulePublicBooking` |
| `POST /identity/challenges`, `/verifications` | reutiliza | `recovery` (códigos SMS) |
| `POST /booking-proposals` | **novo** | tabela de propostas |
| `GET /bookings`, `/bookings/{id}` | **novo** | consulta por sessão de cliente |
| `POST /handoffs` | **novo** | evento `staffnotify` e tabela de encaminhamentos |

Os atuais fluxos públicos autenticam por *token de marcação*; a Emma autentica por *sessão de cliente* (telemóvel verificado). Daí o «novo» em `GET /bookings`.

## Erros

`application/problem+json` (RFC 9457) com `title` em português de Portugal e um `code` estável (`slot_unavailable`, `proposal_expired`, `identity_failed`, `cancellation_window_closed`, `version_conflict`, …). A Emma traduz a partir do `code`, não do texto.

## Versões

O caminho leva a versão maior (`/assistant/v1`). Dentro da v1 só há alterações aditivas. Retirar algo anuncia-se com `Deprecation` e `Sunset` com pelo menos 6 meses de antecedência.

## Antes de ligar a Emma a uma barbearia real

Estes pontos estão também em `x-go-live-requirements` no contrato.

- Funcionalidade `assistant_api` nos entitlements, **desligada por defeito** e ativada por barbearia (hoje não existe, por isso nenhum plano a inclui).
- Gestão de chaves no Superadmin (criar, revogar, rodar).
- Tabelas de propostas, chaves de idempotência, sessões de cliente e encaminhamentos.
- Contrato de tratamento de dados (art. 28.º RGPD) com o fornecedor do modelo; aviso ao cliente de que está a falar com uma assistente automática.
- Auditoria de cada ação, com o telemóvel mascarado nos registos.
- Limites de pedidos por chave, telemóvel e IP, e custo do SMS controlado.
- Testes de integração: conflito de horário, prazo de cancelamento, versão, plano, e isolamento entre barbearias.

## Fora do âmbito desta versão

Pagamentos, avaliações, marketing, e qualquer ação de gestão (serviços, horários, equipa). A Emma é só para clientes finais. Voz e WhatsApp são canais da Emma; este contrato apenas regista o canal na confirmação.
