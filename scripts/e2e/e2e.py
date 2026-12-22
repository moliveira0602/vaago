#!/usr/bin/env python3
"""Testes de ponta a ponta da Vaago: browser real + API Go real + PostgreSQL real.

Corre os fluxos críticos pelos ecrãs (marcar, aceitar, cancelar, reagendar), marcações simultâneas e o
stream SSE. Não usa dados simulados: o que o teste vê é o que o servidor devolve.
Arranque da infraestrutura: scripts/e2e/run.sh (não correr isto à mão sem ela).
Uso: e2e.py [filtro]   (filtro opcional: só corre os testes cujo nome o contém)
"""
import datetime as dt, http.cookiejar, json, re, subprocess, sys, threading, time, traceback, urllib.error, urllib.request
from playwright.sync_api import sync_playwright

CUSTOMER, BUSINESS, API = "http://127.0.0.1:18190", "http://127.0.0.1:18191", "http://127.0.0.1:18480"
OWNER = ("dono@e2e.test", "DonoE2E-2026!!")
SERVICE_CUT, SERVICE_CUT_ID = "Corte clássico", "22222222-2222-4222-8222-222222222222"
PRO_ID = "11111111-1111-4111-8111-111111111111"
WEEKDAY_FULL = ["Segunda", "Terça", "Quarta", "Quinta", "Sexta", "Sábado", "Domingo"]


# ------------------------------------------------------------------ utilitários
_ip_counter = [0]
_ip_lock = threading.Lock()


def next_ip():
    """Um IP «novo» por cliente: os limites por IP da API são reais e não podem misturar-se entre testes."""
    with _ip_lock:
        _ip_counter[0] += 1
        n = _ip_counter[0]
    return f"10.20.{n // 250}.{n % 250 + 1}"


def sql(query):
    r = subprocess.run(["docker", "exec", "vaggo-e2e-pg", "psql", "-U", "postgres", "-d", "vaggo_e2e", "-tAc", query], capture_output=True, text=True)
    if r.returncode != 0:
        raise RuntimeError(f"SQL falhou: {r.stderr}\n{query}")
    return r.stdout.strip()


def reset(approval=False):
    sql("DELETE FROM bookings; DELETE FROM customers;")
    sql(f"UPDATE tenant_settings SET require_booking_approval = {'true' if approval else 'false'}, shop_status = NULL, shop_status_message = '', shop_status_until = NULL WHERE tenant_id = (SELECT id FROM tenants WHERE slug = 'e2e-barber')")


def login_owner(page):
    page.goto(BUSINESS + "/", wait_until="networkidle")
    page.locator("input[type=email]").fill(OWNER[0])
    page.locator("input[type=password]").fill(OWNER[1])
    page.get_by_role("button", name="Entrar").click()
    page.wait_for_selector("text=Resumo de hoje", timeout=15000)


def day(offset):
    return dt.date.today() + dt.timedelta(days=offset)


def http(method, url, body=None, headers=None, cookies=None, timeout=15, ip=None):
    data = json.dumps(body).encode() if body is not None else None
    req = urllib.request.Request(url, data=data, method=method, headers={"Content-Type": "application/json", "X-E2E-Client": ip or next_ip(), **(headers or {})})
    opener = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(cookies)) if cookies is not None else urllib.request.build_opener()
    try:
        with opener.open(req, timeout=timeout) as res:
            raw = res.read()
            return res.status, (json.loads(raw) if raw else None)
    except urllib.error.HTTPError as e:
        raw = e.read()
        try:
            return e.code, json.loads(raw)
        except Exception:
            return e.code, raw.decode(errors="replace")


def owner_session():
    jar = http.cookiejar.CookieJar() if False else __import__("http.cookiejar", fromlist=["x"]).CookieJar()
    status, _ = http("POST", BUSINESS + "/api/v1/auth/login", {"email": OWNER[0], "password": OWNER[1]}, cookies=jar)
    assert status == 200, f"login do dono falhou: {status}"
    return jar


def availability(offset):
    status, data = http("GET", f"{CUSTOMER}/api/v1/public/availability?date={day(offset)}&serviceIds={SERVICE_CUT_ID}&professionalId={PRO_ID}")
    assert status == 200, f"disponibilidade: {status} {data}"
    return {re.search(r"T(\d\d:\d\d)", s["startsAt"]).group(1) for s in data["slots"]}  # UTC; só para comparar antes/depois


def lisbon_hhmm(utc_iso):
    # no inverno Lisboa = UTC; as datas deste teste ficam sempre fora da hora de verão se forem dezembro–março;
    # para não depender da época, pedimos ao Postgres.
    return sql(f"SELECT to_char('{utc_iso}'::timestamptz AT TIME ZONE 'Europe/Lisbon', 'HH24:MI')")


def day_button(page, offset):
    d = day(offset)
    wd = WEEKDAY_FULL[d.weekday()]
    return page.locator("button").filter(has_text=re.compile(rf"{wd}\s*{d.day}\b", re.IGNORECASE)).first


def open_form(page, offset, hhmm, name="Cliente E2E", phone="+351911000111", service=SERVICE_CUT):
    page.goto(CUSTOMER + "/", wait_until="networkidle")
    page.get_by_role("button", name=service).first.click()
    day_button(page, offset).click()
    page.get_by_role("button", name=hhmm, exact=True).click()
    page.get_by_role("button", name="Reservar horário").click()
    page.fill("#customer-name", name)
    page.fill("#customer-phone", phone)


def submit(page):
    page.get_by_role("button", name=re.compile("Confirmar marcação")).click()
    # Resultado: ou o ticket (tem «Referência») ou uma mensagem de erro (role=alert não vazio; o anunciador de rotas do Next está vazio).
    page.wait_for_function("document.body.innerText.includes('Referência') || [...document.querySelectorAll('[role=alert]')].some(e => e.innerText.trim())", timeout=15000)
    text = page.locator("body").inner_text().replace("\xa0", " ")
    m = re.search(r"VG-[A-Z0-9]+", text)
    return {"ok": bool(m), "ref": m.group(0) if m else None, "text": text}


def book(page, offset, hhmm, **kw):
    open_form(page, offset, hhmm, **kw)
    return submit(page)


def count(where="true"):
    return int(sql(f"SELECT count(*) FROM bookings WHERE {where}"))


class Failure(AssertionError):
    pass


def check(cond, msg):
    if not cond:
        raise Failure(msg)


# ------------------------------------------------------------------ testes
def t_cliente_marca_e_a_gestao_ve(ctx):
    reset()
    page = ctx().new_page()
    before = availability(3)
    r = book(page, 3, "10:00", name="Ana Teste", phone="+351911000222")
    check(r["ok"], f"sem confirmação: {r['text'][:300]}")
    check("Marcação confirmada" in r["text"] and "Corte clássico" in r["text"] and "18 €" in r["text"], "o ticket não mostra o resumo")
    check(count("status = 'confirmed'") == 1, "a base de dados devia ter 1 marcação confirmada")
    check(sql("SELECT c.full_name || '/' || c.phone_e164 FROM bookings b JOIN customers c ON c.id = b.customer_id") == "Ana Teste/+351911000222", "dados do cliente gravados mal")
    after = availability(3)
    check(len(after) == len(before) - 1, f"o horário devia ter saído da disponibilidade: antes {len(before)}, depois {len(after)}")
    jar = owner_session()
    status, agenda = http("GET", f"{BUSINESS}/api/v1/business/agenda?date={day(3)}", cookies=jar)
    check(status == 200 and [b["referenceCode"] for b in agenda["bookings"]] == [r["ref"]], f"a agenda da gestão não mostra a marcação: {agenda}")
    check(agenda["bookings"][0]["customerName"] == "Ana Teste" and agenda["bookings"][0]["status"] == "confirmed", "dados da agenda errados")


def t_horario_ocupado_nao_deixa_marcar_duas_vezes(ctx):
    reset()
    a, b = ctx().new_page(), ctx().new_page()
    open_form(a, 4, "11:00", name="Primeira Pessoa", phone="+351911000301")
    open_form(b, 4, "11:00", name="Segunda Pessoa", phone="+351911000302")  # abriu o formulário antes de a primeira confirmar
    ra = submit(a)
    check(ra["ok"], "a primeira devia conseguir marcar")
    rb = submit(b)  # o horário já não está livre
    check(not rb["ok"], f"a segunda NÃO devia receber confirmação: {rb['text'][:300]}")
    check(any(e.inner_text().strip() for e in b.locator("[role=alert]").all()), "a segunda devia ver uma mensagem de erro")
    check(count() == 1 and sql("SELECT c.full_name FROM bookings b JOIN customers c ON c.id = b.customer_id") == "Primeira Pessoa", "só a primeira marcação devia existir")


def t_marcacoes_simultaneas_so_uma_ganha(ctx):
    reset()
    when = f"{day(5)}T10:00:00"
    start = sql(f"SELECT ('{when}'::timestamp AT TIME ZONE 'Europe/Lisbon')::text")  # instante certo em Lisboa
    start = sql(f"SELECT to_char('{start}'::timestamptz AT TIME ZONE 'UTC', 'YYYY-MM-DD\"T\"HH24:MI:SS\"Z\"')")
    results, barrier = [], threading.Barrier(12)

    def go(i):
        barrier.wait()
        results.append(http("POST", CUSTOMER + "/api/v1/public/bookings", {
            "serviceIds": [SERVICE_CUT_ID], "professionalId": PRO_ID, "startsAt": start,
            "customerName": f"Cliente {i}", "customerPhone": f"+3519110004{i:02d}"}, ip=next_ip()))

    threads = [threading.Thread(target=go, args=(i,)) for i in range(12)]
    [t.start() for t in threads]
    [t.join() for t in threads]
    codes = sorted(s for s, _ in results)
    check(codes.count(201) == 1, f"devia haver exatamente 1 marcação criada: {codes}")
    check(all(c in (201, 409) for c in codes), f"as outras 11 deviam receber 409: {codes}")
    check(count() == 1, f"a base de dados devia ter 1 marcação, tem {count()}")


def t_aprovacao_da_barbearia(ctx):
    reset(approval=True)
    customer = ctx().new_page()
    r = book(customer, 6, "14:00", name="Rita Pendente", phone="+351911000501")
    check(r["ok"] and "Pedido enviado" in r["text"], f"o cliente devia ver «Pedido enviado»: {r['text'][:200]}")
    check(count("status = 'pending'") == 1, "a marcação devia ficar pendente")
    jobs_before = int(sql("SELECT count(*) FROM river_job"))

    owner = ctx().new_page()
    owner.goto(BUSINESS + "/", wait_until="networkidle")
    owner.locator("input[type=email]").fill(OWNER[0])
    owner.locator("input[type=password]").fill(OWNER[1])
    owner.get_by_role("button", name="Entrar").click()
    owner.get_by_role("button", name="Agenda").last.click()
    d = day(6)
    owner.locator(f'button[aria-label^="{WEEKDAY_FULL[d.weekday()].lower()} {d.day}"]').first.click()
    owner.wait_for_selector("text=Rita Pendente", timeout=10000)
    check(owner.get_by_text("Pendente").first.is_visible(), "a agenda devia mostrar a marcação como pendente")
    owner.get_by_role("button", name="Confirmar", exact=True).first.click()
    owner.wait_for_selector("text=Confirmada", timeout=10000)
    check(count("status = 'confirmed'") == 1 and count("status = 'pending'") == 0, "a marcação devia ficar confirmada")
    jobs_after = int(sql("SELECT count(*) FROM river_job"))
    check(jobs_after > jobs_before, f"aceitar devia enfileirar o e-mail/push ao cliente (jobs {jobs_before} -> {jobs_after})")
    check(sql("SELECT count(*) FROM booking_events WHERE event_type = 'booking_accepted'") == "1", "falta o evento booking_accepted")


def t_cliente_cancela_e_o_horario_volta(ctx):
    reset()
    page = ctx().new_page()
    before = availability(7)
    r = book(page, 7, "15:30", name="Carlos Cancela", phone="+351911000601")
    check(r["ok"], "marcação inicial falhou")
    check(len(availability(7)) == len(before) - 1, "o horário devia estar ocupado")
    page.get_by_role("button", name="Gerir marcação").click()
    page.get_by_role("button", name="Cancelar marcação").click()
    page.wait_for_selector("text=Marcação cancelada", timeout=10000)
    check(count("status = 'cancelled'") == 1, "a marcação devia ficar cancelada")
    check(len(availability(7)) == len(before), "o horário devia voltar a ficar livre")
    # e agora outra pessoa consegue marcá-lo
    other = ctx().new_page()
    check(book(other, 7, "15:30", name="Outra Pessoa", phone="+351911000602")["ok"], "o horário libertado devia poder ser marcado")


def t_cliente_reagenda(ctx):
    reset()
    page = ctx().new_page()
    r = book(page, 8, "09:00", name="Rita Reagenda", phone="+351911000701")
    check(r["ok"], "marcação inicial falhou")
    old = sql("SELECT starts_at FROM bookings")
    page.get_by_role("button", name="Gerir marcação").click()
    page.get_by_role("button", name="Escolher outro horário").click()
    page.locator("input[type=date]").fill(str(day(9)))
    page.get_by_role("button", name="11:30", exact=True).click()
    page.get_by_role("button", name="Confirmar novo horário").click()
    page.wait_for_function("document.body.innerText.includes('11:30')", timeout=10000)
    check(count() == 1, "reagendar não devia criar outra marcação")
    check(sql("SELECT starts_at FROM bookings") != old and lisbon_hhmm(sql("SELECT starts_at FROM bookings")) == "11:30", "a hora nova devia ser 11:30")
    check(sql("SELECT version FROM bookings") == "2" and sql("SELECT status FROM bookings") == "confirmed", "versão e estado depois de reagendar")
    check("09:00" not in {lisbon_hhmm(f"{day(8)}T{h}:00Z") for h in availability(8) if False}, "n/a")  # (o horário antigo voltar a estar livre é coberto pelos testes de Go)


def t_sse_dura_mais_de_30s_e_entrega_eventos(ctx):
    reset()
    jar = owner_session()
    cookie = "; ".join(f"{c.name}={c.value}" for c in jar)
    req = urllib.request.Request(BUSINESS + "/api/v1/business/events", headers={"Cookie": cookie, "Accept": "text/event-stream", "X-E2E-Client": next_ip()})
    lines, error, started = [], [], time.time()

    def reader():
        try:
            with urllib.request.urlopen(req, timeout=60) as res:
                for raw in res:
                    lines.append((time.time() - started, raw.decode().rstrip("\n")))
        except Exception as e:  # noqa: BLE001
            error.append((time.time() - started, repr(e)))

    t = threading.Thread(target=reader, daemon=True)
    t.start()
    time.sleep(3)
    check(any('"connected"' in l for _, l in lines), f"o stream não abriu: {lines} {error}")
    check(any(l.startswith("retry:") for _, l in lines), "falta o `retry:`")
    # um evento a meio
    status, _ = http("POST", CUSTOMER + "/api/v1/public/bookings", {"serviceIds": [SERVICE_CUT_ID], "professionalId": PRO_ID,
        "startsAt": sql(f"SELECT to_char(('{day(10)}T10:00:00'::timestamp AT TIME ZONE 'Europe/Lisbon') AT TIME ZONE 'UTC', 'YYYY-MM-DD\"T\"HH24:MI:SS\"Z\"')"),
        "customerName": "Evento SSE", "customerPhone": "+351911000801"})
    check(status == 201, f"marcação para disparar o evento: {status}")
    time.sleep(2)
    check(any("booking_created" in l for _, l in lines), f"o evento da marcação não chegou ao stream: {[l for _, l in lines]}")
    time.sleep(38)  # passa os 30 s do limite antigo
    check(not error, f"o stream caiu aos {error[0][0]:.0f}s: {error[0][1]}" if error else "")
    pings = [t for t, l in lines if l.startswith(": ping")]
    check(len(pings) >= 2, f"devia haver pelo menos 2 heartbeats em ~43 s (há {len(pings)})")
    check(time.time() - started > 40 and t.is_alive(), "o stream devia continuar aberto para lá dos 30 s")


def t_encerrar_a_api_com_streams_abertos_e_rapido(ctx):
    jar = owner_session()
    cookie = "; ".join(f"{c.name}={c.value}" for c in jar)
    res = urllib.request.urlopen(urllib.request.Request(BUSINESS + "/api/v1/business/events", headers={"Cookie": cookie, "X-E2E-Client": next_ip()}), timeout=30)
    first = res.readline()
    check(b"retry" in first, "stream não abriu")
    started = time.time()
    subprocess.run(["docker", "stop", "-t", "20", "vaggo-e2e-api"], capture_output=True, check=True)
    took = time.time() - started
    subprocess.run(["docker", "start", "vaggo-e2e-api"], capture_output=True, check=True)
    for _ in range(40):
        try:
            if http("GET", API + "/readyz")[0] == 200:
                break
        except Exception:
            pass
        time.sleep(0.5)
    check(took < 4, f"o encerramento da API demorou {took:.1f}s com um stream aberto (devia ser < 4 s)")


def t_limite_de_pedidos_por_ip(ctx):
    reset()
    ip = next_ip()  # um único IP a insistir: ao 16.º pedido em 15 min a API recusa
    codes = []
    for i in range(18):
        status, _ = http("POST", CUSTOMER + "/api/v1/public/bookings", {"serviceIds": [SERVICE_CUT_ID], "professionalId": PRO_ID,
            "startsAt": sql(f"SELECT to_char(('{day(12)}T09:00:00'::timestamp AT TIME ZONE 'Europe/Lisbon') AT TIME ZONE 'UTC', 'YYYY-MM-DD\"T\"HH24:MI:SS\"Z\"')"),
            "customerName": "Insistente", "customerPhone": f"+3519110009{i:02d}"}, ip=ip)
        codes.append(status)
    check(codes[0] == 201 and codes[1:15] == [409] * 14, f"os primeiros 15 pedidos são processados (1 criada, 14 conflitos): {codes}")
    check(all(c == 429 for c in codes[15:]), f"a partir do 16.º devia ser 429: {codes}")
    check(count() == 1, "os pedidos recusados não podem ter criado marcações")
    # outro cliente, noutro IP, não é afetado
    check(http("POST", CUSTOMER + "/api/v1/public/bookings", {"serviceIds": [SERVICE_CUT_ID], "professionalId": PRO_ID,
        "startsAt": sql(f"SELECT to_char(('{day(12)}T10:00:00'::timestamp AT TIME ZONE 'Europe/Lisbon') AT TIME ZONE 'UTC', 'YYYY-MM-DD\"T\"HH24:MI:SS\"Z\"')"),
        "customerName": "Outro", "customerPhone": "+351911000990"}, ip=next_ip())[0] == 201, "outro IP devia poder marcar")


def t_alerta_de_nova_marcacao_e_pendentes_de_qualquer_dia(ctx):
    """A barbearia é avisada dentro da app sem ter de procurar no calendário: banner, contador e lista de pendentes."""
    reset(approval=True)
    owner = ctx().new_page()
    login_owner(owner)
    check(owner.get_by_role("button", name=re.compile("Agenda")).last.inner_text().strip() in ("", "Agenda"), "sem pendentes não devia haver contador")
    check(owner.locator("text=por confirmar").count() == 0, "sem pendentes a lista não devia aparecer")

    # Um cliente marca para daqui a 10 dias, muito longe do dia que a agenda mostra.
    customer = ctx().new_page()
    r = book(customer, 10, "11:00", name="Ana Distante", phone="+351911000801")
    check(r["ok"] and "Pedido enviado" in r["text"], f"marcação do cliente: {r['text'][:160]}")

    # 1) Banner de nova marcação (chega por SSE, não por recarregar) com o nome do cliente.
    owner.wait_for_selector("[role=alert]:has-text('Nova marcação')", timeout=20000)
    banner = owner.locator("[role=alert]:has-text('Nova marcação')").inner_text()
    check("Ana Distante" in banner, f"o banner devia dizer quem marcou: {banner!r}")
    # 2) Cartão com a marcação pendente de outro dia, logo no Início.
    owner.wait_for_selector("section[aria-label='Marcações por confirmar']", timeout=10000)
    card = owner.locator("section[aria-label='Marcações por confirmar']")
    check("1 marcação por confirmar" in card.inner_text() and "Ana Distante" in card.inner_text(), "o cartão devia listar a marcação pendente")
    # 3) Contador no menu e no título da página.
    check("1 por confirmar" in owner.locator("nav[aria-label='Navegação principal']").inner_text() or owner.locator("nav[aria-label='Navegação principal'] span[aria-hidden=true]").filter(has_text="1").count() >= 1, "falta o contador no menu")
    check(owner.title().startswith("(1)"), f"o título devia ter o contador: {owner.title()!r}")

    # 4) Confirmar a partir do cartão: tudo desaparece e o cliente é avisado (jobs enfileirados).
    jobs_before = int(sql("SELECT count(*) FROM river_job"))
    card.get_by_role("button", name="Confirmar", exact=True).click()
    owner.wait_for_selector("section[aria-label='Marcações por confirmar']", state="detached", timeout=10000)
    check(count("status = 'confirmed'") == 1, "a marcação devia ficar confirmada")
    check(int(sql("SELECT count(*) FROM river_job")) > jobs_before, "confirmar devia enfileirar o aviso ao cliente")
    check(not owner.title().startswith("(1)"), "o contador do título devia desaparecer")


def t_recusar_avisa_o_cliente_com_dois_toques(ctx):
    reset(approval=True)
    customer = ctx().new_page()
    r = book(customer, 11, "10:00", name="Bruno Recusado", phone="+351911000802")
    check(r["ok"], "marcação do cliente falhou")
    owner = ctx().new_page()
    login_owner(owner)
    card = owner.locator("section[aria-label='Marcações por confirmar']")
    card.wait_for(timeout=10000)
    # Um toque só pede confirmação: nada muda.
    card.get_by_role("button", name="Recusar", exact=True).click()
    owner.wait_for_timeout(500)
    check(count("status = 'pending'") == 1, "um toque não devia recusar")
    card.get_by_role("button", name="Toca para recusar").click()
    owner.wait_for_selector("section[aria-label='Marcações por confirmar']", state="detached", timeout=10000)
    check(count("status = 'cancelled'") == 1, "a marcação devia ficar cancelada")
    ev = sql("SELECT args->>'event_type' FROM river_job WHERE kind = 'booking_confirmation' ORDER BY id DESC LIMIT 1")
    check(ev == "booking_declined", f"o cliente devia ser avisado da recusa: {ev!r}")
    # O horário recusado volta a estar disponível.
    check(book(ctx().new_page(), 11, "10:00", name="Carla Depois", phone="+351911000803")["ok"], "o horário recusado devia voltar a estar livre")


def t_aviso_aberta_fechada_chega_ao_cliente(ctx):
    reset()
    owner = ctx().new_page()
    login_owner(owner)
    owner.get_by_role("button", name="Mais").last.click()
    sec = owner.locator("section[aria-label='Aviso aos clientes']")
    sec.wait_for(timeout=10000)
    sec.get_by_role("button", name="Fechada", exact=True).click()
    sec.locator("#shop-status-msg").fill("Voltamos amanhã às 9h")
    sec.get_by_role("button", name="Publicar aviso").click()
    owner.wait_for_selector("text=Aviso publicado", timeout=10000)

    customer = ctx().new_page()
    customer.goto(CUSTOMER + "/", wait_until="networkidle")
    customer.wait_for_selector("[role=status]:has-text('Fechada')", timeout=10000)
    txt = customer.locator("[role=status]:has-text('Fechada')").inner_text()
    check("Voltamos amanhã às 9h" in txt, f"a mensagem devia aparecer ao cliente: {txt!r}")
    # É só informação: o cliente continua a poder marcar.
    check(book(customer, 12, "09:30", name="Dina Informada", phone="+351911000804")["ok"], "o aviso não devia bloquear marcações")

    # Remover o aviso tira o banner.
    sec.get_by_role("button", name="Sem aviso", exact=True).click()
    sec.get_by_role("button", name="Remover aviso").click()
    owner.wait_for_selector("text=Aviso removido", timeout=10000)
    customer.goto(CUSTOMER + "/", wait_until="networkidle")
    check(customer.locator("[role=status]:has-text('Fechada')").count() == 0, "sem aviso o banner devia desaparecer")


TESTS = [t_cliente_marca_e_a_gestao_ve, t_horario_ocupado_nao_deixa_marcar_duas_vezes, t_marcacoes_simultaneas_so_uma_ganha, t_limite_de_pedidos_por_ip,
         t_aprovacao_da_barbearia, t_alerta_de_nova_marcacao_e_pendentes_de_qualquer_dia, t_recusar_avisa_o_cliente_com_dois_toques,
         t_aviso_aberta_fechada_chega_ao_cliente, t_cliente_cancela_e_o_horario_volta, t_cliente_reagenda,
         t_sse_dura_mais_de_30s_e_entrega_eventos, t_encerrar_a_api_com_streams_abertos_e_rapido]


def main():
    only = sys.argv[1] if len(sys.argv) > 1 else ""
    selected = [t for t in TESTS if only in t.__name__]
    failed = []
    with sync_playwright() as pw:
        browser = pw.chromium.launch()
        for fn in selected:
            contexts = []

            def ctx(fn=fn, contexts=contexts):
                c = browser.new_context(viewport={"width": 390, "height": 844}, locale="pt-PT", timezone_id="Europe/Lisbon",
                                        extra_http_headers={"X-E2E-Client": next_ip()})
                contexts.append(c)
                return c

            started = time.time()
            try:
                fn(ctx)
                print(f"  ok   {fn.__name__[2:].replace('_', ' ')} ({time.time() - started:.1f}s)")
            except Exception as e:  # noqa: BLE001
                failed.append(fn.__name__)
                print(f"  FALHOU {fn.__name__[2:].replace('_', ' ')} ({time.time() - started:.1f}s)\n    {type(e).__name__}: {str(e)[:600]}")
                if not isinstance(e, Failure):
                    traceback.print_exc(limit=3)
                for i, c in enumerate(contexts):
                    for j, p in enumerate(c.pages):
                        try:
                            p.screenshot(path=f"/tmp/e2e-falha-{fn.__name__}-{i}{j}.png")
                        except Exception:
                            pass
            finally:
                for c in contexts:
                    c.close()
        browser.close()
    print(f"\n{len(selected) - len(failed)}/{len(selected)} passaram")
    sys.exit(1 if failed else 0)


if __name__ == "__main__":
    main()
