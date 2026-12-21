# Revisão técnica — 15 de dezembro de 2026

## Estado encontrado

O monorepo contém três aplicações Next.js, pacotes partilhados de UI/tipos/validação e uma API Go com PostgreSQL e River. O código evoluiu além da fase Foundation indicada anteriormente no roadmap. A aplicação Customer tem o fluxo de reserva, a Business tem operações básicas e o Smart Push tem backend e interface, mas o conjunto ainda não está validado como MVP de produção.

## Cobertura por área

| Área | Implementado | Trabalho pendente |
| --- | --- | --- |
| Multi-tenancy e autenticação | Resolução de tenant, sessões de equipa, associação a estabelecimentos; contas individuais dos barbeiros ligadas ao perfil profissional, alteração de palavra-passe e isolamento de reservas/tokens testados em PostgreSQL real | Testes HTTP de resolução por host e de todas as rotas cross-tenant; gestão geral de utilizadores |
| Reservas e disponibilidade | Cálculo de horários, criação transacional, constraint contra sobreposição, bloqueio por profissional/dia, buffers persistidos, consulta e cancelamento por token; concorrência do mesmo horário e de horários adjacentes testada. Reagendamento por token com versão, disponibilidade própria e novos jobs implementado e testado nesta continuação | Testes River/transação ponta a ponta e validação em browsers/dispositivos reais |
| Customer PWA | Fluxo de seis ecrãs, ICS, manifest, Service Worker, Push Assistant e recuperação por código | Teste de duração <30s e validação em iOS/Android; política de retenção do acesso guardado no dispositivo |
| Business PWA | Dashboard, agenda diária, clientes, transições de estado, SSE no mesmo processo; vista própria do barbeiro e criação de acesso pela gestão. Gestão de serviços, perfis profissionais, horários semanais e ausências implementada nesta continuação; criação/cancelamento/reagendamento emitem eventos SSE locais | Validar os novos formulários em browser; agenda por semana/mês/profissional e sincronização SSE entre instâncias |
| Smart Push | Subscrições, VAPID, jobs de confirmação/lembrete, gateway e handoff | Chaves VAPID nos ambientes, limitação de frequência e testes de entrega/retries com serviços reais |
| Superadmin | Shell visual | Autenticação na app, dados reais, gestão de tenants/planos/flags |
| Infraestrutura | Docker Compose, Caddy, migrations e seeds | Verificação de deploy TLS, CSP nas apps, auditoria administrativa, backups, observabilidade e operação em múltiplas instâncias |

## Correções nesta continuação

- Corrigida a compilação Go no resgate de handoff (`Commit`/`Rollback` com contexto HTTP).
- O envio de teste Push exige token de reserva e confirma que a subscrição pertence ao mesmo cliente e tenant.
- O transporte de Push bloqueia redirecionamentos, ligações a endereços privados após DNS e portas diferentes de 443.
- O worker pode repetir uma notificação que falhou; eventos já aceites continuam idempotentes.
- Respostas Web Push não aceites deixam de ser registadas como entregas aceites; o endpoint de teste devolve erro nesses casos.
- A PWA encaminha o host original ao backend, aceita o código de continuação e mantém a última reserva acessível no dispositivo.
- Os proxies locais das PWAs apontam por padrão para a porta `8080`, como no Docker Compose.
- A app Business usa o fuso do estabelecimento e evita sobrescrever uma transição de estado concorrente.
- A confirmação da reserva volta a verificar a disponibilidade sob bloqueio transacional por profissional/dia, incluindo as pausas entre serviços.
- O cancelamento respeita a antecedência configurada para o estabelecimento e a PWA mostra a política e o erro aplicável.
- Foram removidos indicadores operacionais fictícios da consola Superadmin e o aviso fixo de "aberto agora" da Customer PWA.
- Os buffers anterior e posterior de cada serviço passam a ser guardados na reserva; a disponibilidade respeita o intervalo ocupado mesmo após editar o catálogo (`000007_booking_buffer_snapshots.up.sql`).
- Foi acrescentada uma suíte PostgreSQL isolada para criação, consulta, cancelamento, isolamento de tenants, buffers, concorrência e prazo de cancelamento, com execução reproduzível em `backend/scripts/test-integration.sh`.
- Cada barbeiro tem login individual associado ao seu perfil; a API filtra agenda e dashboard por profissional, restringe alteração de marcações alheias, clientes e gestão de acessos. A gestão cria acessos para profissionais sem conta; cada utilizador pode alterar a palavra-passe.
- A gestão pode criar e editar serviços, atribuir profissionais, alterar preço/duração/buffers e ativar ou desativar a oferta; alterações são isoladas por estabelecimento e auditadas.
- A gestão pode criar e editar perfis profissionais, impedir desativação com reservas futuras e configurar expediente e pausas semanais sem sobreposição.
- A gestão pode criar, editar e remover ausências por profissional no fuso do estabelecimento. A API serializa a alteração com novas reservas do mesmo profissional/dia e recusa ausências sobre reservas ativas, incluindo os buffers guardados.
- O cliente pode reagendar uma reserva confirmada com o token de acesso, respeitando o prazo de antecedência e a disponibilidade. A operação preserva preço/duração e buffers guardados, atualiza a versão e enfileira novos lembretes; os jobs anteriores ficam obsoletos pela versão.
- Criação, cancelamento e reagendamento emitem eventos SSE para a agenda da gestão no mesmo processo da API.
- Foram acrescentados e executados cenários de integração PostgreSQL para gestão de catálogo/horários e reagendamento, incluindo isolamento entre tenants e rejeição de versões antigas.

## Validação e limites

- Compilação Go da API e do worker: passou no Docker.
- Testes Go: passaram, incluindo a rejeição de destinos Push inseguros.
- TypeScript das três apps: passou.
- Builds de produção das três apps Next.js: passaram em Node Linux local. O build no host macOS não arrancou por falta do pacote SWC nativo e indisponibilidade de DNS para descarregá-lo.
- Encaminhamento do host público por `node:http` até à API local: confirmado com resposta 200 do tenant de desenvolvimento.
- Endpoints públicos da API local: serviços (3), profissionais (2) e disponibilidade (39 horários para o serviço consultado em 16/12) responderam 200. Este smoke test usou o container de desenvolvimento já em execução, não uma instalação nova da imagem final.
- Após atualizar os containers locais, `/readyz` e `/api/v1/public/tenant` responderam 200; o perfil devolveu a antecedência e o texto de cancelamento esperados.
- Os testes PostgreSQL de integração passaram; os cenários concorrentes e de buffers também passaram em 10 execuções consecutivas. O script completo executou todos os testes Go e removeu a base temporária.
- O teste de integração de acessos verificou isolamento entre dois barbeiros, operações permitidas, criação de conta pela gestão e alteração de palavra-passe. Em `localhost:3001`, ambas as contas de demonstração iniciaram sessão; agenda própria respondeu 200, clientes e gestão de acessos responderam 403, e a conta da gestão consultou a equipa com 200.
- Não foram executados testes HTTP ponta a ponta, de entrega Web Push com serviços reais nem testes em dispositivos reais.
- A configuração local inspecionada está em desenvolvimento e não contém chaves VAPID; a entrega Push permanece desativada neste ambiente.
- Em reservas anteriores à migration 000007, o preenchimento dos buffers usa o catálogo atual; valores históricos alterados antes da migration não podem ser reconstruídos automaticamente.
- Nesta continuação, a compilação/testes Go passaram com Go 1.23 temporário em `/tmp`; todos os testes de integração passaram numa base isolada PostgreSQL 14 após aplicar as migrations. Os builds de produção Customer e Business passaram no host macOS após disponibilizar em `node_modules` os binários opcionais SWC e lightningcss que faltavam à instalação local. A suite Docker com PostgreSQL 16 não foi executada porque o daemon Docker não está disponível.
- O teste anterior de acesso de barbeiros tinha uma data relativa próxima da meia-noite, que colocava uma das duas marcações no dia seguinte. A fixture foi fixada ao meio-dia e a suite passou.

## Próxima sequência recomendada

1. Repetir `sh backend/scripts/test-integration.sh` num ambiente com Docker/PostgreSQL 16 ativo e validar os fluxos em browsers/dispositivos reais.
2. Completar vistas semana/mês/profissional e sincronização SSE entre instâncias.
3. Testar o fluxo de reserva e Push em browsers/dispositivos reais; adicionar testes HTTP cross-tenant e integração dos jobs River com a transação de reserva.
4. Construir a consola Superadmin com autenticação e dados reais antes de a disponibilizar publicamente.

## Revisão de qualidade — 21 de dezembro de 2026

- `pnpm typecheck` voltou a passar em todos os pacotes (faltava `@types/node` em `@vaggo/config`); builds de produção das três apps passam.
- Cabeçalhos de segurança e CSP nas três apps (`packages/security-headers.mjs`); `X-Powered-By` removido; Business/Admin marcadas `noindex`.
- Service Worker: o clique em notificações deixava passar URLs `//host-externo` (open redirect); agora só aceita caminhos da mesma origem.
- Acessibilidade da Customer PWA: labels ligados aos campos (`htmlFor`/`id`), `autocomplete`/`inputMode`, `aria-pressed` nos serviços e datas, `role="alert"` nos erros, foco visível global.
- Páginas `error` e `not-found` em cada app, em vez dos ecrãs por omissão do Next.
- CI em `.github/workflows/ci.yml` (typecheck + build web; `go vet` + `go test`). Os testes de integração PostgreSQL continuam a exigir Docker e não correm no CI.
- Não verificado nesta revisão: backend Go (sem toolchain Go nem Docker nesta máquina) e fluxos no browser (API indisponível).

### Consola Superadmin (21/12/2026)

- Nova app `apps/admin`: login (rejeita e termina a sessão de contas sem `isSuperadmin`), visão geral (reservas, utilizadores, subscrições push, estado da fila River), estabelecimentos (ativar/suspender com confirmação), funcionalidades (criar e ligar/desligar flags) e auditoria (últimos 100 eventos).
- Nova API `backend/internal/admin`, atrás de `RequireAuth` + `RequireSuperadmin`: `GET /admin/overview`, `GET /admin/tenants`, `PATCH /admin/tenants/{id}/status`, `GET|POST /admin/flags`, `PUT /admin/flags/{key}`, `GET /admin/audit`. Cada alteração grava em `audit_logs` na mesma transação.
- Limite de tentativas de login (5 falhas por e-mail+IP em 15 min → 429), em memória, por instância.
- Estado de verificação: frontend com typecheck e build a passar; backend com `gofmt`, `go vet` e `go test ./...` a passar (Go 1.23). Testes de integração dos endpoints admin em `backend/internal/admin/admin_integration_test.go` (controlo de acesso 401/403 em todas as rotas, contagens, mudança de estado com auditoria e idempotência, flags, listagem de auditoria e limite de tentativas de login), executados com sucesso numa base PostgreSQL 14 temporária; correm também em `sh backend/scripts/test-integration.sh` (PostgreSQL 16, Docker).
- Em desenvolvimento, `owner@barbearia-central.localhost` é criado como superadmin (ver `ensureDevOwner`); em produção é preciso criar a conta de superadmin por outra via (não existe ainda fluxo de convite).
