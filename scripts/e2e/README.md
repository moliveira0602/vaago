# Testes de ponta a ponta (E2E)

`scripts/e2e/run.sh [filtro]` (ou `pnpm test:e2e`) levanta, em contentores e portas locais, um Postgres 16, a API compilada
a partir do código atual e as apps de cliente e de gestão, e corre o Chromium (Playwright) contra elas. Não toca em produção.

Requisitos: Docker e `python3` com Playwright (`pip install playwright && playwright install chromium`).
Demora cerca de 1 min 30 s, dos quais ~45 s são o teste de SSE (tem de ficar aberto mais de 30 s).

| Teste | O que garante |
|---|---|
| cliente marca e a gestão vê | fluxo completo no browser, com o aviso a chegar à agenda |
| horário ocupado não deixa marcar duas vezes | o segundo cliente é recusado e vê uma mensagem clara |
| marcações simultâneas só uma ganha | 12 pedidos em paralelo: exatamente 1 criada |
| limite de pedidos por IP | do 16.º pedido em diante a API responde 429; outro IP não é afetado |
| aprovação da barbearia | a barbearia aceita no ecrã; fica `confirmed` e os jobs de aviso são enfileirados |
| cliente cancela / reagenda | o horário antigo volta a ficar livre |
| SSE dura mais de 30 s | `retry`, heartbeats e eventos; a ligação não cai ao fim de 30 s |
| encerrar a API com streams abertos | `docker stop` termina em poucos segundos, sem ficar preso nas ligações SSE |
| pedido de horário, proposta e aceite | o cliente pede um horário sem escolher no calendário; a barbearia é avisada (banner e contador), propõe um horário e o cliente aceita com um toque: marcação confirmada mesmo com aprovação manual |
| conversa da marcação e aviso de atraso | perto da hora o cliente avisa um atraso com um toque; a barbearia responde com uma resposta pronta; o aviso ao cliente não leva o texto |
| recusar pedido, bloquear e desligar mensagens | recusa com dois toques; cliente bloqueado não escreve; com as mensagens desligadas desaparece «Pedir horário» e a API recusa pedidos novos |

Cada «cliente» dos testes tem o seu IP (cabeçalho `X-E2E-Client`, convertido em `X-Forwarded-For` pelo `server.py`),
para os limites por IP da API, que são reais, não se misturarem entre testes. Só existe no servidor de testes.

Em caso de falha, o `e2e.py` grava capturas de ecrã em `/tmp/e2e-falha-<teste>-NN.png`.
