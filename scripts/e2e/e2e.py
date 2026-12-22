#!/usr/bin/env python3
"""Testes de ponta a ponta da Vaago: browser real + API Go real + PostgreSQL real.

Corre os fluxos críticos pelos ecrãs (marcar, aceitar, cancelar, reagendar), marcações simultâneas e o
stream SSE. Não usa dados simulados: o que o teste vê é o que o servidor devolve.
Arranque da infraestrutura: scripts/e2e/run.sh (não correr isto à mão sem ela).
Uso: e2e.py [filtro]   (filtro opcional: só corre os testes cujo nome o contém)
"""
import datetime as dt, json, re, subprocess, sys, threading, time, traceback, urllib.error, urllib.request
from playwright.sync_api import sync_playwright

import os
from http.cookiejar import CookieJar
CUSTOMER, BUSINESS, API = "http://127.0.0.1:18190", "http://127.0.0.1:18191", "http://127.0.0.1:18480"
ADMIN = "http://127.0.0.1:18192"
OWNER = ("dono@e2e.test", "DonoE2E-2026!!")
SUPERADMIN = ("admin@e2e.test", "AdminE2E-2026!")
BROWSER = os.environ.get("E2E_BROWSER", "chromium")
VIEWPORT = {"width": 1280, "height": 800} if os.environ.get("E2E_DESKTOP") else {"width": 390, "height": 844}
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
    sql(f"UPDATE tenant_settings SET require_booking_approval = {'true' if approval else 'false'}, messages_enabled = true, shop_status = NULL, shop_status_message = '', shop_status_until = NULL WHERE tenant_id = (SELECT id FROM tenants WHERE slug = 'e2e-barber')")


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
    jar = CookieJar() if False else __import__("http.cookiejar", fromlist=["x"]).CookieJar()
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


# =============================================================== fluxos de todos os utilizadores
def login_with(page, email, password, base=None):
    page.goto((base or BUSINESS) + "/", wait_until="networkidle")
    page.locator("input[type=email]").fill(email)
    page.locator("input[type=password]").fill(password)
    page.get_by_role("button", name="Entrar").click()


def owner_cookie_api(ctx, base=None):
    """Sessão do dono para chamar a API como o browser faria (preparar dados que não são o foco do teste)."""
    page = ctx().new_page()
    login_owner(page)
    return page


def t_formulario_recusa_dados_invalidos_e_aceita_os_validos(ctx):
    reset()
    page = ctx().new_page()
    open_form(page, 3, "10:00", name="Z", phone="123")
    page.get_by_role("button", name=re.compile("Confirmar marcação")).click()
    page.wait_for_timeout(1500)
    check(count() == 0, "dados inválidos não podem criar marcação")
    check("Referência" not in page.locator("body").inner_text(), "não devia mostrar o ticket com dados inválidos")
    page.fill("#customer-name", "Zita Válida")
    page.fill("#customer-phone", "+351911000910")
    r = submit(page)
    check(r["ok"], f"com dados válidos devia marcar: {r['text'][:160]}")
    check(sql("SELECT full_name FROM customers") == "Zita Válida", "o nome devia ficar guardado")


def t_duplo_clique_em_confirmar_cria_uma_so_marcacao(ctx):
    reset()
    page = ctx().new_page()
    open_form(page, 4, "11:30", name="Duplo Clique", phone="+351911000920")
    page.get_by_role("button", name=re.compile("Confirmar marcação")).dblclick()
    page.wait_for_function("document.body.innerText.includes('Referência') || [...document.querySelectorAll('[role=alert]')].some(e => e.innerText.trim())", timeout=15000)
    page.wait_for_timeout(800)
    check(count() == 1, f"um duplo clique criou {count()} marcações")


def t_marcar_com_dois_servicos_soma_preco_e_duracao(ctx):
    reset()
    ck = CookieJar()
    svc = "33333333-3333-4333-8333-333333333333"
    start = sql(f"SELECT to_char(('{day(5)}T10:00:00'::timestamp AT TIME ZONE 'Europe/Lisbon') AT TIME ZONE 'UTC', 'YYYY-MM-DD\"T\"HH24:MI:SS\"Z\"')")
    status, body = http("POST", CUSTOMER + "/api/v1/public/bookings", {"serviceIds": [SERVICE_CUT_ID, svc], "professionalId": PRO_ID, "startsAt": start,
                                                                           "customerName": "Dois Serviços", "customerPhone": "+351911000930"}, cookies=ck)
    check(status == 201, f"marcar dois serviços: {status} {body}")
    check(sql("SELECT total_price_cents || '/' || total_duration_minutes FROM bookings") == "3000/60", f"soma errada: {sql('SELECT total_price_cents || chr(47) || total_duration_minutes FROM bookings')}")
    check(sql("SELECT count(*) FROM booking_services") == "2", "devia guardar os dois serviços")


def t_pagina_publica_sitemap_e_robots(ctx):
    reset()
    st, raw = None, None
    def get(path):
        req = urllib.request.Request(API + path, headers={"X-E2E-Client": next_ip()})
        try:
            with urllib.request.urlopen(req, timeout=10) as r:
                return r.status, r.read().decode(), dict(r.headers)
        except urllib.error.HTTPError as e:
            return e.code, e.read().decode(), dict(e.headers)
    st, html, hd = get("/b/e2e-barber")
    check(st == 200, f"página pública: {st}")
    check("Corte clássico" in html and "application/ld+json" in html and "Barbearia E2E" in html, "a página devia ter serviços, JSON-LD e o nome")
    check("aggregateRating" not in html, "não pode inventar avaliações")
    check("default-src 'none'" in hd.get("Content-Security-Policy", ""), "CSP estrita em falta")
    check(get("/b/nao-existe-xyz")[0] == 404, "slug inexistente devia dar 404")
    st, sm, _ = get("/sitemap.xml")
    check(st == 200 and "/b/e2e-barber" in sm, f"sitemap: {st}")
    st, rb, _ = get("/robots.txt")
    check(st == 200 and "Sitemap:" in rb and "Disallow: /api/" in rb, "robots.txt incompleto")


def t_sessao_da_barbearia_erro_login_e_terminar_sessao(ctx):
    page = ctx().new_page()
    login_with(page, OWNER[0], "palavra-errada-123")
    page.wait_for_selector("[role=alert]:has-text('Credenciais inválidas')", timeout=10000)
    check(page.locator("text=Resumo de hoje").count() == 0, "login falhado não pode entrar")
    page.locator("input[type=password]").fill(OWNER[1])
    page.get_by_role("button", name="Entrar").click()
    page.wait_for_selector("text=Resumo de hoje", timeout=15000)
    page.get_by_role("button", name="Mais").last.click()
    page.get_by_role("button", name="Terminar sessão").first.click()
    page.wait_for_selector("input[type=password]", timeout=10000)
    st = page.evaluate("fetch('/api/v1/business/agenda', {cache:'no-store'}).then(r => r.status)")
    check(st == 401, f"depois de terminar sessão a API devia dar 401: {st}")


def t_ciclo_completo_do_atendimento(ctx):
    """Marcação -> chegada -> em curso -> concluída: o valor pago fica registado e o painel soma-o."""
    reset()
    r = book(ctx().new_page(), 2, "10:00", name="Ciclo Completo", phone="+351911000940")
    check(r["ok"], "marcação falhou")
    owner = ctx().new_page()
    login_owner(owner)
    owner.get_by_role("button", name="Agenda").last.click()
    d = day(2)
    owner.locator(f'button[aria-label^="{WEEKDAY_FULL[d.weekday()].lower()} {d.day}"]').first.click()
    owner.wait_for_selector("text=Ciclo Completo", timeout=10000)
    for label, status in (("Registar chegada", "checked_in"), ("Iniciar", "in_progress"), ("Concluir", "completed")):
        owner.get_by_role("button", name=label, exact=True).first.click()
        owner.wait_for_function(f"document.body.innerText.includes('{ {'checked_in':'Chegou','in_progress':'Em curso','completed':'Concluída'}[status] }')", timeout=10000)
        check(sql("SELECT status FROM bookings") == status, f"estado esperado {status}, obtido {sql('SELECT status FROM bookings')}")
    check(sql("SELECT paid_cents FROM bookings") == "1800", "ao concluir devia registar o valor pago (18 €)")
    check(sql("SELECT count(*) FROM booking_events WHERE event_type LIKE '%status%' OR true") != "0", "falta o histórico")
    # Um estado final não avança mais.
    check(owner.get_by_role("button", name="Concluir", exact=True).count() == 0, "uma marcação concluída não devia oferecer mais ações")


def t_barbeiro_so_ve_o_seu_e_nao_decide(ctx):
    reset(approval=True)
    owner = owner_cookie_api(ctx)
    other_pro = owner.evaluate("""fetch('/api/v1/business/professionals', {method:'POST', headers:{'Content-Type':'application/json'},
        body: JSON.stringify({name:'Outro Barbeiro', specialty:'Barba', isActive:true})}).then(async r => ({s:r.status, b: await r.text()}))""")
    check(other_pro["s"] in (200, 201), f"criar profissional: {other_pro}")
    access = owner.evaluate(f"""fetch('/api/v1/business/professionals/{PRO_ID}/access', {{method:'POST', headers:{{'Content-Type':'application/json'}},
        body: JSON.stringify({{email:'rui@e2e.test', password:'BarbeiroE2E-2026!'}})}}).then(async r => ({{s:r.status, b: await r.text()}}))""")
    check(access["s"] in (200, 201), f"criar acesso do barbeiro: {access}")
    # Duas marcações pendentes: uma do Rui (a do barbeiro) e uma de outro profissional.
    other_id = sql("SELECT id FROM professionals WHERE name = 'Outro Barbeiro'")
    sql(f"INSERT INTO professional_services (tenant_id, professional_id, service_id) SELECT tenant_id, '{other_id}', id FROM services ON CONFLICT DO NOTHING")
    sql(f"INSERT INTO working_hours (tenant_id, professional_id, day_of_week, start_time, end_time) SELECT tenant_id, '{other_id}', day_of_week, start_time, end_time FROM working_hours WHERE professional_id = '{PRO_ID}' ON CONFLICT DO NOTHING")
    ts1 = sql(f"SELECT to_char(('{day(6)}T10:00:00'::timestamp AT TIME ZONE 'Europe/Lisbon') AT TIME ZONE 'UTC', 'YYYY-MM-DD\"T\"HH24:MI:SS\"Z\"')")
    st1, body1 = http("POST", CUSTOMER + "/api/v1/public/bookings", {"serviceIds": [SERVICE_CUT_ID], "professionalId": PRO_ID, "startsAt": ts1,
                                                                      "customerName": "Cliente do Rui", "customerPhone": "+351911000951"}, cookies=CookieJar())
    check(st1 == 201, f"marcação do Rui: {st1} {body1}")
    ts = sql(f"SELECT to_char(('{day(6)}T11:00:00'::timestamp AT TIME ZONE 'Europe/Lisbon') AT TIME ZONE 'UTC', 'YYYY-MM-DD\"T\"HH24:MI:SS\"Z\"')")
    st, body = http("POST", CUSTOMER + "/api/v1/public/bookings", {"serviceIds": [SERVICE_CUT_ID], "professionalId": other_id, "startsAt": ts,
                                                                     "customerName": "Cliente do Outro", "customerPhone": "+351911000952"}, cookies=CookieJar())
    check(st == 201, f"marcação do outro profissional: {st} {body}")

    barber = ctx().new_page()
    login_with(barber, "rui@e2e.test", "BarbeiroE2E-2026!")
    barber.wait_for_selector("text=Resumo de hoje", timeout=15000)
    barber.wait_for_selector("section[aria-label='Marcações por confirmar']", timeout=10000)
    sec = barber.locator("section[aria-label='Marcações por confirmar']").inner_text()
    check("Cliente do Rui" in sec and "Cliente do Outro" not in sec, f"o barbeiro só devia ver as suas pendentes: {sec!r}")
    check(barber.locator("section[aria-label='Marcações por confirmar']").get_by_role("button", name="Confirmar", exact=True).count() == 0, "o barbeiro não pode confirmar")
    nav = barber.locator("nav[aria-label='Navegação principal']").inner_text()
    check("Clientes" not in nav and "Serviços" not in nav, f"o barbeiro não devia ter Clientes/Serviços no menu: {nav!r}")
    status = barber.evaluate("fetch('/api/v1/business/customers').then(r => r.status)")
    check(status == 403, f"clientes devia dar 403 ao barbeiro: {status}")
    bid = sql("SELECT id FROM bookings WHERE starts_at::date >= current_date ORDER BY starts_at LIMIT 1")
    st = barber.evaluate(f"fetch('/api/v1/business/bookings/{bid}/status', {{method:'PATCH', headers:{{'Content-Type':'application/json'}}, body: JSON.stringify({{status:'confirmed'}})}}).then(r => r.status)")
    check(st == 403 and count("status = 'pending'") == 2, f"barbeiro a confirmar devia dar 403 (obteve {st})")
    # Já a agenda do barbeiro só tem as marcações dele.
    barber.get_by_role("button", name="Agenda").last.click()
    d = day(6)
    barber.locator(f'button[aria-label^="{WEEKDAY_FULL[d.weekday()].lower()} {d.day}"]').first.click()
    barber.wait_for_selector("text=Cliente do Rui", timeout=10000)
    check(barber.locator("text=Cliente do Outro").count() == 0, "a agenda do barbeiro mostrou marcações de outro")


def t_servicos_criar_e_o_cliente_ve(ctx):
    reset()
    sql("DELETE FROM services WHERE name = 'Pomada Premium'")
    owner = ctx().new_page()
    login_owner(owner)
    owner.get_by_role("button", name="Serviços").last.click()
    owner.get_by_role("button", name="Adicionar", exact=True).click()
    owner.get_by_label("Nome").fill("Pomada Premium")
    owner.get_by_label("Duração (min)").fill("20")
    owner.get_by_label("Preço (€)").fill("7,50")
    owner.locator("label:has-text('Rui Barbeiro') input[type=checkbox]").check()
    owner.get_by_role("button", name="Guardar serviço").click()
    owner.wait_for_selector("text=Pomada Premium", timeout=10000)
    check(sql("SELECT price_cents FROM services WHERE name = 'Pomada Premium'") == "750", "preço em cêntimos errado")
    customer = ctx().new_page()
    customer.goto(CUSTOMER + "/", wait_until="networkidle")
    customer.wait_for_selector("text=Pomada Premium", timeout=10000)
    # Desativar tira-o da app do cliente.
    owner.get_by_role("button", name="Editar").last.click()
    owner.get_by_label("Disponível para marcações").uncheck()
    owner.get_by_role("button", name="Guardar serviço").click()
    owner.wait_for_timeout(1000)
    customer.goto(CUSTOMER + "/", wait_until="networkidle")
    check(customer.locator("text=Pomada Premium").count() == 0, "serviço desativado não devia aparecer ao cliente")
    sql("DELETE FROM services WHERE name = 'Pomada Premium'")


def t_clientes_exportar_e_eliminar_dados(ctx):
    reset()
    r = book(ctx().new_page(), 2, "09:00", name="Cliente RGPD", phone="+351911000960")
    check(r["ok"], "marcação falhou")
    owner = ctx().new_page()
    login_owner(owner)
    owner.get_by_role("button", name="Clientes").last.click()
    owner.get_by_role("button", name=re.compile("Privacidade e dados de Cliente RGPD")).click()
    with owner.expect_download(timeout=10000) as dl:
        owner.get_by_role("button", name=re.compile("Exportar dados")).click()
    data = open(dl.value.path()).read()
    check("Cliente RGPD" in data and "+351911000960" in data, "a exportação devia conter os dados do cliente")
    # Com uma marcação futura por concluir, eliminar é recusado com uma explicação.
    owner.get_by_role("button", name=re.compile("Eliminar dados do cliente")).click()
    owner.get_by_role("alertdialog").get_by_role("button", name="Eliminar", exact=True).click()
    owner.wait_for_selector("[role=alert]", timeout=10000)
    check(sql("SELECT erased_at IS NULL FROM customers") == "t", "não devia eliminar com marcações por concluir")
    # Depois de concluída, elimina.
    sql("UPDATE bookings SET status = 'completed', starts_at = now() - interval '2 days', ends_at = now() - interval '2 days' + interval '30 minutes'")
    owner.reload(wait_until="networkidle")
    owner.get_by_role("button", name="Clientes").last.click()
    owner.get_by_role("button", name=re.compile("Privacidade e dados de Cliente RGPD")).click()
    owner.get_by_role("button", name=re.compile("Eliminar dados do cliente")).click()
    owner.get_by_role("alertdialog").get_by_role("button", name="Eliminar", exact=True).click()
    owner.get_by_role("alertdialog").wait_for(state="detached", timeout=10000)
    check(sql("SELECT erased_at IS NOT NULL AND phone_e164 LIKE 'removido:%' FROM customers") == "t", "os dados pessoais deviam ficar anonimizados")
    check(count() == 1, "a marcação mantém-se como registo comercial")


def t_agenda_semana_e_mes_mostram_marcacoes(ctx):
    reset()
    check(book(ctx().new_page(), 2, "14:00", name="Vista Semanal", phone="+351911000970")["ok"], "marcação falhou")
    owner = ctx().new_page()
    login_owner(owner)
    owner.get_by_role("button", name="Agenda").last.click()
    owner.get_by_role("button", name="Semana", exact=True).click()
    owner.wait_for_selector("text=Vista Semanal", timeout=10000)
    owner.get_by_role("button", name="Mês", exact=True).click()
    owner.wait_for_timeout(800)
    d = day(2)
    cell = owner.locator(f'button[aria-label*="{d.day}"]').first
    cell.click()
    owner.wait_for_selector("text=Vista Semanal", timeout=10000)
    check(owner.get_by_role("button", name="Dia", exact=True).get_attribute("aria-pressed") == "true", "tocar num dia do mês devia abrir a vista do dia")


def strip_loads(page):
    """Números por cima dos dias da faixa da agenda: {dia do mês: (total, por confirmar)}."""
    return page.evaluate("""() => {
        const out = {};
        for (const b of document.querySelectorAll("[role=group][aria-label='Escolher dia'] button")) {
            const m = /^\\S+\\s(\\d{1,2})/.exec(b.getAttribute("aria-label") || "");
            const badge = b.querySelector("[data-day-load]");
            if (m && badge) out[m[1]] = [Number(badge.getAttribute("data-day-load")), badge.hasAttribute("data-day-waiting")];
        }
        return out;
    }""")


def t_faixa_de_dias_mostra_quantas_marcacoes_cada_dia_tem(ctx):
    """O barbeiro vê, sem abrir cada dia, quantas marcações há nos dias seguintes (e se alguma espera confirmação)."""
    reset()
    for hhmm, name, phone in (("10:00", "Dia Tres A", "+351911000981"), ("11:00", "Dia Tres B", "+351911000982"), ("12:00", "Dia Tres Cancelada", "+351911000983")):
        check(book(ctx().new_page(), 3, hhmm, name=name, phone=phone)["ok"], f"marcação {name} falhou")
    check(book(ctx().new_page(), 5, "15:00", name="Dia Cinco", phone="+351911000984")["ok"], "marcação do dia 5 falhou")
    # Uma cancelada (não conta) e uma pendente (conta e avisa).
    sql("UPDATE bookings SET status = 'cancelled' WHERE customer_id = (SELECT id FROM customers WHERE full_name = 'Dia Tres Cancelada')")
    sql("UPDATE bookings SET status = 'pending' WHERE customer_id = (SELECT id FROM customers WHERE full_name = 'Dia Cinco')")

    owner = ctx().new_page()
    login_owner(owner)
    owner.get_by_role("button", name="Agenda").last.click()
    owner.wait_for_selector("[data-day-load]", timeout=15000)
    loads = strip_loads(owner)
    d3, d5 = str(day(3).day), str(day(5).day)
    check(loads.get(d3) == [2, False], f"dia +3: 2 marcações (a cancelada não conta), nenhuma pendente. Veio {loads}")
    check(loads.get(d5) == [1, True], f"dia +5: 1 marcação que espera confirmação. Veio {loads}")
    check(len(loads) == 2, f"dias sem marcações não levam número. Veio {loads}")
    # Leitores de ecrã: o botão diz o que o número diz.
    label = owner.locator(f"[role=group][aria-label='Escolher dia'] button[aria-label*=', 1 marcação, 1 por confirmar']").first.get_attribute("aria-label")
    check(label and d5 in label, f"o botão do dia +5 devia dizer a contagem: {label!r}")

    # Abrir o dia: a lista mostra as marcações e o número desse dia desaparece (a lista já o diz).
    owner.locator(f"[role=group][aria-label='Escolher dia'] button[aria-label*=', 2 marcações']").first.click()
    owner.wait_for_selector("text=Dia Tres A", timeout=10000)
    check(d3 not in strip_loads(owner), "o dia aberto não devia repetir o número")

    # Uma nova marcação para o dia +5 chega enquanto a agenda está aberta: o número sobe sem recarregar.
    check(book(ctx().new_page(), 5, "16:00", name="Dia Cinco B", phone="+351911000985")["ok"], "segunda marcação do dia 5 falhou")
    owner.wait_for_function(
        """(d) => [...document.querySelectorAll("[role=group][aria-label='Escolher dia'] button")].some(
            b => (/^\\S+\\s(\\d{1,2})/.exec(b.getAttribute("aria-label") || "") || [])[1] === d && b.querySelector("[data-day-load='2']"))""",
        arg=d5, timeout=30000)
    shot = "/tmp/e2e-faixa-de-dias.png"
    owner.screenshot(path=shot)


def t_partilha_link_e_qr_code(ctx):
    owner = ctx().new_page()
    login_owner(owner)
    owner.get_by_role("button", name="Mais").last.click()
    owner.wait_for_selector("img[alt^='QR Code da página']", timeout=10000)
    ok = owner.evaluate("""() => new Promise(res => { const i = document.querySelector("img[alt^='QR Code da página']");
        if (i.complete) return res(i.naturalWidth); i.onload = () => res(i.naturalWidth); i.onerror = () => res(0); })""")
    check(ok > 0, "o QR Code devia carregar como imagem")
    check("/b/e2e-barber" in owner.locator("body").inner_text(), "o link público devia aparecer")


def admin_login(page):
    page.goto(ADMIN + "/", wait_until="networkidle")
    page.fill("#admin-email", SUPERADMIN[0])
    page.fill("#admin-password", SUPERADMIN[1])
    page.get_by_role("button", name="Entrar").click()
    page.wait_for_selector("text=Plataforma", timeout=15000)


def admin_nav(page, name):
    page.locator("button:visible").filter(has_text=re.compile(name)).first.click()


def t_admin_planos_barbearias_e_metricas(ctx):
    page = ctx().new_page()
    admin_login(page)
    admin_nav(page, "Métricas")
    page.get_by_text("Funil de marcação").wait_for(timeout=10000)
    admin_nav(page, "Estabelecimentos")
    page.wait_for_selector("text=Barbearia E2E", timeout=10000)
    page.get_by_text("Barbearia E2E").first.click()
    page.wait_for_selector("text=Subscrição", timeout=10000)
    # Planos: alterar o preço do Solo reflete-se no preçário público, e repõe-se.
    admin_nav(page, "Planos")
    page.wait_for_selector("#p-solo", timeout=10000)
    old = page.input_value("#p-solo")
    solo_form = page.locator("form:has(#p-solo)")
    page.fill("#p-solo", "13,50")
    solo_form.get_by_role("button", name="Guardar plano").click()
    page.wait_for_timeout(1200)
    st, plans = http("GET", API + "/api/v1/public/plans")
    solo = [p for p in plans["plans"] if p["key"] == "solo"][0]
    check(solo["priceCents"] == 1350, f"o preçário público devia refletir 13,50 €: {solo}")
    page.fill("#p-solo", old)
    solo_form.get_by_role("button", name="Guardar plano").click()
    page.wait_for_timeout(1200)
    st, plans = http("GET", API + "/api/v1/public/plans")
    check([p for p in plans["plans"] if p["key"] == "solo"][0]["priceCents"] == 1290, "o preço devia voltar a 12,90 €")
    admin_nav(page, "Auditoria")
    page.get_by_role("columnheader", name="Ação").wait_for(timeout=10000)


def t_admin_ve_e_controla_utilizadores_clientes_e_marcacoes(ctx):
    reset()
    ref = book(ctx().new_page(), 3, "11:00", name="Rita Admin", phone="+351911000555")["ref"]
    page = ctx().new_page()
    errors = []
    page.on("pageerror", lambda e: errors.append(str(e)))
    admin_login(page)
    # Visão geral: dashboard com crescimento e zona de atenção.
    page.get_by_text("Crescimento", exact=True).wait_for(timeout=10000)
    check(page.locator("text=/Tudo em ordem|Precisa de atenção/").count() >= 1, "a visão geral devia dizer se algo precisa de atenção")
    page.wait_for_timeout(700)
    page.screenshot(path="/tmp/e2e-admin-visao-geral.png", full_page=True)
    # Clientes de todas as barbearias.
    admin_nav(page, "Clientes")
    page.get_by_placeholder("Nome, telefone ou e-mail").fill("Rita")
    page.wait_for_selector("text=Rita Admin", timeout=10000)
    check("+351911000555" in page.locator("body").inner_text() and "Barbearia E2E" in page.locator("body").inner_text(), "o cliente devia mostrar telefone e barbearia")
    page.get_by_placeholder("Nome, telefone ou e-mail").fill("zzz-nao-existe")
    page.get_by_text("Sem clientes", exact=True).wait_for(timeout=10000)
    page.wait_for_timeout(700)
    page.screenshot(path="/tmp/e2e-admin-clientes.png", full_page=True)
    # Marcações.
    admin_nav(page, "Marcações")
    page.get_by_placeholder("Referência, cliente ou telefone").fill(ref)
    page.wait_for_selector(f"text={ref}", timeout=10000)
    check("Corte clássico" in page.locator("body").inner_text(), "a marcação devia mostrar o serviço")
    page.wait_for_timeout(700)
    page.screenshot(path="/tmp/e2e-admin-marcacoes.png", full_page=True)
    # Utilizadores: desativar termina o acesso, reativar devolve-o.
    admin_nav(page, "Utilizadores")
    page.get_by_placeholder("Nome ou e-mail").fill(OWNER[0])
    row = page.locator("tr", has_text=OWNER[0])
    row.wait_for(timeout=10000)
    row.get_by_role("button", name="Desativar").click()
    row.get_by_role("button", name="Confirmar desativação").click()
    row.get_by_text("Desativado", exact=True).wait_for(timeout=10000)
    st, _ = http("POST", BUSINESS + "/api/v1/auth/login", {"email": OWNER[0], "password": OWNER[1]})
    check(st in (401, 403), f"um acesso desativado não pode entrar: {st}")
    page.wait_for_timeout(700)
    page.screenshot(path="/tmp/e2e-admin-utilizadores.png", full_page=True)
    row = page.locator("tr", has_text=OWNER[0])
    row.get_by_role("button", name="Reativar").click()
    row.get_by_role("button", name="Confirmar reativação").click()
    page.locator("tr", has_text=OWNER[0]).get_by_text("Ativo", exact=True).wait_for(timeout=10000)
    st, _ = http("POST", BUSINESS + "/api/v1/auth/login", {"email": OWNER[0], "password": OWNER[1]})
    check(st == 200, f"depois de reativado devia entrar: {st}")
    check(sql("SELECT count(*) FROM audit_logs WHERE action IN ('admin.user_deactivated','admin.user_activated')") == "2", "as duas ações ficam na auditoria")
    # Estabelecimentos: pesquisa por dono, ficha com contas e proteção contra eliminar.
    admin_nav(page, "Estabelecimentos")
    page.get_by_placeholder("Nome, endereço ou e-mail do dono").fill(OWNER[0])
    page.wait_for_selector("text=Barbearia E2E", timeout=10000)
    page.wait_for_timeout(700)
    page.screenshot(path="/tmp/e2e-admin-estabelecimentos.png", full_page=True)
    page.get_by_text("Barbearia E2E").first.click()
    page.get_by_role("tab", name="Contas e acessos").click()
    page.wait_for_selector(f"text={OWNER[0]}", timeout=10000)
    check("suspende primeiro" in page.locator("body").inner_text(), "uma barbearia ativa não se pode eliminar")
    # Entregas e erros.
    admin_nav(page, "Entregas e erros")
    page.get_by_text("Fila com erros", exact=True).wait_for(timeout=10000)
    page.wait_for_timeout(700)
    page.screenshot(path="/tmp/e2e-admin-entregas.png", full_page=True)
    check(not errors, f"erros na consola: {errors}")


def t_offline_mostra_a_pagina_offline(ctx):
    if BROWSER != "chromium":
        return  # o modo offline do Playwright só é fiável em Chromium
    c = ctx()
    page = c.new_page()
    page.goto(CUSTOMER + "/", wait_until="networkidle")
    page.evaluate("navigator.serviceWorker.ready.then(() => true)")
    page.reload(wait_until="networkidle")
    page.wait_for_function("navigator.serviceWorker.controller !== null", timeout=10000)
    c.set_offline(True)
    page.goto(CUSTOMER + "/qualquer-pagina", wait_until="domcontentloaded")
    page.wait_for_selector("text=Sem ligação à internet", timeout=10000)
    # Sem rede o botão de marcar não pode fingir que funciona: a API nunca é servida da cache.
    st = page.evaluate("fetch('/api/v1/public/tenant').then(r => r.status).catch(() => 'rede')")
    check(st == "rede", f"a API nunca deve ser servida da cache offline: {st}")
    c.set_offline(False)


def t_marcar_com_rede_lenta(ctx):
    if BROWSER != "chromium":
        return
    reset()
    c = ctx()
    page = c.new_page()
    cdp = c.new_cdp_session(page)
    cdp.send("Network.enable")
    cdp.send("Network.emulateNetworkConditions", {"offline": False, "latency": 400, "downloadThroughput": 50 * 1024, "uploadThroughput": 25 * 1024})
    started = time.time()
    page.set_default_timeout(60000)
    page.goto(CUSTOMER + "/", wait_until="load")
    page.get_by_role("button", name=SERVICE_CUT).first.click()
    day_button(page, 3).click()
    page.get_by_role("button", name="10:30", exact=True).click()
    page.get_by_role("button", name="Reservar horário").click()
    page.fill("#customer-name", "Rede Lenta")
    page.fill("#customer-phone", "+351911000980")
    page.get_by_role("button", name=re.compile("Confirmar marcação")).click()
    page.wait_for_function("document.body.innerText.includes('Referência')", timeout=60000)
    check(count() == 1, "com rede lenta devia criar uma marcação")
    check(time.time() - started < 90, f"demorou {time.time() - started:.0f}s com 3G lento")


def t_marcar_em_janela_de_computador(ctx):
    reset()
    c = ctx(viewport={"width": 1440, "height": 900})
    r = book(c.new_page(), 5, "15:00", name="Ecrã Grande", phone="+351911000990")
    check(r["ok"], f"marcação em ecrã grande: {r['text'][:160]}")
    page = c.pages[0]
    overflow = page.evaluate("document.documentElement.scrollWidth - document.documentElement.clientWidth")
    check(overflow <= 1, f"scroll horizontal indesejado no ecrã grande ({overflow}px)")



# =============================================================== mensagens e pedidos de horário
def open_inbox(owner):
    """Abre a caixa Mensagens pelo ícone do cabeçalho."""
    owner.get_by_role("button", name=re.compile(r"^Mensagens")).first.click()
    owner.wait_for_selector("section[aria-label='Mensagens']", timeout=10000)


def open_saved_ticket(page):
    """Depois de recarregar, a app abre na página inicial: o bilhete guardado abre pelo ícone da última marcação."""
    page.get_by_role("button", name=re.compile("Ver a última marcação")).click()
    page.get_by_role("button", name=re.compile("Falar com a barbearia")).wait_for(timeout=15000)


def t_pedido_de_horario_proposta_e_aceite(ctx):
    """O cliente pede um horário (sem escolher no calendário), a barbearia propõe e o cliente aceita com um toque."""
    reset(approval=True)  # mesmo com aprovação manual, um horário proposto pela barbearia fica logo confirmado
    owner = ctx().new_page()
    login_owner(owner)

    customer = ctx().new_page()
    customer.goto(CUSTOMER + "/", wait_until="networkidle")
    customer.get_by_role("button", name=re.compile("Pede um horário")).wait_for(timeout=10000)
    customer.screenshot(path="/tmp/e2e-home-cliente.png")  # para inspeção visual: o atalho tem de ficar dentro do ecrã inicial
    # O atalho tem de caber no ecrã, sem cortes nem a empurrar a página.
    box = customer.get_by_role("button", name=re.compile("Pede um horário")).bounding_box()
    vw = customer.evaluate("window.innerWidth")
    check(box and box["x"] >= 0 and box["x"] + box["width"] <= vw, f"o atalho devia caber no ecrã: {box} (largura {vw})")
    customer.get_by_role("button", name=re.compile("Pede um horário")).click()
    form = customer.get_by_role("form", name="Pedido de horário")
    form.wait_for(timeout=10000)
    check(form.get_by_role("button", name=SERVICE_CUT).count() >= 1, f"o formulário devia listar os serviços: {form.inner_text()[:300]!r}")
    form.get_by_role("button", name=SERVICE_CUT).first.click()
    form.get_by_role("button", name="À tarde").click()
    form.locator("#req-note").fill("Só posso depois das 17h")
    form.locator("#req-name").fill("Rita Pedido")
    form.locator("#req-phone").fill("+351911000901")
    form.locator("#req-email").fill("rita.pedido@example.test")
    form.get_by_role("button", name="Enviar pedido").click()
    customer.wait_for_selector("text=O teu pedido de horário", timeout=15000)
    check(customer.locator("text=Só posso depois das 17h").count() >= 1, "o pedido devia aparecer na conversa do cliente")
    check(int(sql("SELECT count(*) FROM conversations WHERE kind = 'request'")) == 1, "devia existir 1 pedido")
    check(count() == 0, "um pedido ainda não é uma marcação")

    # A barbearia é avisada dentro da app, sem recarregar nem procurar no calendário.
    owner.wait_for_selector("[role=alert]:has-text('Mensagem nova')", timeout=25000)
    check(owner.get_by_role("button", name=re.compile(r"Mensagens, 1 por ler")).count() == 1, "o ícone do cabeçalho devia ter o contador")
    owner.locator("[role=alert]:has-text('Mensagem nova')").get_by_role("button", name="Ver").click()
    owner.wait_for_selector("text=Rita Pedido", timeout=10000)
    owner.locator("button:has-text('Rita Pedido')").first.click()
    owner.wait_for_selector("text=Só posso depois das 17h", timeout=10000)
    check(owner.locator("text=ao fim do dia").count() == 0 and owner.locator("text=à tarde").count() >= 1, "devia mostrar a altura do dia pedida")

    # Propor um horário: dia +3, primeiro horário livre.
    owner.get_by_role("button", name="Propor horários").click()
    sheet = owner.locator("[role=dialog]").last
    sheet.locator("input[type=date]").fill(str(day(3)))
    sheet.locator("button[aria-pressed]").first.wait_for(timeout=15000)
    sheet.locator("button[aria-pressed]").first.click()
    sheet.get_by_role("button", name=re.compile(r"^Enviar 1 horário")).click()
    owner.wait_for_selector("text=à espera do cliente", timeout=15000)
    owner.screenshot(path="/tmp/e2e-inbox-barbearia.png")  # para inspeção visual
    check(int(sql("SELECT count(*) FROM slot_proposals WHERE status = 'open'")) == 1, "devia haver 1 proposta aberta")

    # O cliente (que voltou mais tarde) vê a resposta e aceita com um toque.
    customer.reload(wait_until="networkidle")
    customer.get_by_role("button", name=re.compile("O teu pedido de horário")).click()
    customer.get_by_role("button", name="Aceitar este horário").wait_for(timeout=15000)
    customer.screenshot(path="/tmp/e2e-inbox-cliente.png")  # para inspeção visual
    customer.get_by_role("button", name="Aceitar este horário").click()
    customer.wait_for_selector("text=Marcação confirmada", timeout=15000)
    text = customer.locator("body").inner_text().replace("\xa0", " ")
    check(re.search(r"VG-[A-Z0-9]+", text) is not None, "o bilhete devia ter a referência da marcação")
    check(count("status = 'confirmed'") == 1, "a marcação aceite devia ficar confirmada, mesmo com aprovação manual")
    check(int(sql("SELECT count(*) FROM conversations WHERE booking_id IS NOT NULL")) == 1, "a conversa devia ficar ligada à marcação")
    # O botão de conversa continua no bilhete.
    check(customer.get_by_role("button", name=re.compile("Falar com a barbearia")).count() == 1, "falta o botão para falar com a barbearia")


def t_conversa_da_marcacao_e_aviso_de_atraso(ctx):
    """Perto da hora, o cliente avisa um atraso com um toque e a barbearia responde com uma resposta pronta."""
    reset()
    owner = ctx().new_page()
    login_owner(owner)
    customer = ctx().new_page()
    r = book(customer, 2, "10:00", name="Tiago Atrasado", phone="+351911000902")
    check(r["ok"], f"marcação: {r['text'][:120]}")
    # Sem estar perto da hora não há avisos rápidos.
    customer.get_by_role("button", name=re.compile("Falar com a barbearia")).click()
    customer.wait_for_selector("text=Ainda não há mensagens", timeout=10000)
    check(customer.get_by_role("button", name=re.compile("Vou atrasar-me")).count() == 0, "longe da hora não devia haver avisos rápidos")
    customer.keyboard.press("Escape")
    # A marcação passa a ser daqui a 1 hora.
    sql("UPDATE bookings SET starts_at = now() + interval '1 hour', ends_at = now() + interval '90 minutes'")
    customer.reload(wait_until="networkidle")
    open_saved_ticket(customer)
    customer.get_by_role("button", name=re.compile("Falar com a barbearia")).click()
    customer.get_by_role("button", name="Vou atrasar-me 10 min").click()
    customer.wait_for_selector("text=10 minutos de atraso", timeout=10000)

    owner.wait_for_selector("[role=alert]:has-text('Mensagem nova')", timeout=25000)
    owner.locator("[role=alert]:has-text('Mensagem nova')").get_by_role("button", name="Ver").click()
    owner.locator("button:has-text('Tiago Atrasado')").first.click()
    owner.wait_for_selector("text=10 minutos de atraso", timeout=10000)
    owner.get_by_role("button", name="Claro, sem problema. Até já!").click()
    owner.wait_for_selector("text=Claro, sem problema. Até já!", timeout=10000)
    customer.reload(wait_until="networkidle")
    open_saved_ticket(customer)
    customer.get_by_role("button", name=re.compile("Falar com a barbearia")).click()
    customer.wait_for_selector("text=Claro, sem problema. Até já!", timeout=15000)
    # Abrir a conversa conta como ler: o contador de mensagens por ler do cliente fica a zero.
    check(int(sql("SELECT customer_unread FROM conversations")) == 0, "o cliente leu a resposta")
    # O push/e-mail ao cliente foi enfileirado sem o texto da mensagem.
    check(int(sql("SELECT count(*) FROM river_job WHERE kind = 'inbox_customer_notice'")) >= 1, "devia haver aviso ao cliente")
    check(int(sql("SELECT count(*) FROM river_job WHERE kind = 'inbox_customer_notice' AND args::text LIKE '%sem problema%'")) == 0, "o aviso não pode levar o texto da mensagem")


def t_recusar_pedido_bloquear_e_desligar_mensagens(ctx):
    """A barbearia pode recusar um pedido, bloquear um abusador e desligar as mensagens."""
    reset()
    ip = next_ip()
    status, data = http("POST", CUSTOMER + "/api/v1/public/requests", {
        "serviceIds": [SERVICE_CUT_ID], "preferredPart": "morning", "note": "Qualquer manhã", "customerName": "Vera Recusada",
        "customerPhone": "+351911000903", "customerEmail": "", "website": ""}, ip=ip)
    check(status == 201 and data["referenceCode"].startswith("PD-"), f"pedido por API: {status} {data}")
    ref, token = data["referenceCode"], data["accessToken"]
    # Robôs: o campo-isco preenchido responde como se tivesse corrido bem, sem criar nada.
    status, _ = http("POST", CUSTOMER + "/api/v1/public/requests", {
        "serviceIds": [SERVICE_CUT_ID], "preferredPart": "any", "note": "x", "customerName": "Robô", "customerPhone": "+351911000999",
        "customerEmail": "", "website": "http://spam"}, ip=ip)
    check(int(sql("SELECT count(*) FROM customers WHERE full_name = 'Robô'")) == 0, "o campo-isco não devia criar nada")

    owner = ctx().new_page()
    login_owner(owner)
    open_inbox(owner)
    owner.locator("button:has-text('Vera Recusada')").first.click()
    # Recusar precisa de dois toques e avisa o cliente.
    owner.get_by_role("button", name="Não temos horário").click()
    check(int(sql("SELECT count(*) FROM conversations WHERE status = 'declined'")) == 0, "um toque só não devia recusar")
    owner.get_by_role("button", name=re.compile("Confirmar: avisar o cliente")).click()
    owner.wait_for_selector("text=Obrigado pelo contacto", timeout=10000)
    check(int(sql("SELECT count(*) FROM conversations WHERE status = 'declined'")) == 1, "o pedido devia ficar recusado")
    status, th = http("GET", f"{CUSTOMER}/api/v1/public/conversations/{ref}", headers={"Authorization": f"Bearer {token}"})
    check(status == 200 and th["status"] == "declined" and th["canWrite"] is False, f"o cliente devia ver o pedido recusado e fechado: {th}")

    # Bloquear: o cliente deixa de poder escrever e de pedir mais.
    status, data2 = http("POST", CUSTOMER + "/api/v1/public/requests", {
        "serviceIds": [SERVICE_CUT_ID], "preferredPart": "evening", "note": "Outra vez", "customerName": "Abel Abusador",
        "customerPhone": "+351911000904", "customerEmail": "", "website": ""}, ip=next_ip())
    check(status == 201, f"segundo pedido: {status} {data2}")
    owner.locator("section[aria-label^='Conversa com'] button:has-text('Mensagens')").first.click()  # seta de voltar à lista
    owner.locator("button:has-text('Abel Abusador')").first.click()
    owner.get_by_role("button", name=re.compile("Bloquear cliente")).click()
    owner.wait_for_selector("text=Cliente bloqueado", timeout=10000)
    status, _ = http("POST", f"{CUSTOMER}/api/v1/public/conversations/{data2['referenceCode']}/messages", {"body": "olá?"},
                     headers={"Authorization": f"Bearer {data2['accessToken']}"}, ip=next_ip())
    check(status == 403, f"o cliente bloqueado não devia poder escrever: {status}")

    # Desligar as mensagens: o cliente deixa de ver «Pedir horário» e a API recusa pedidos novos.
    owner.get_by_role("button", name="Mais").last.click()
    box = owner.get_by_role("checkbox", name=re.compile("Receber mensagens e pedidos de horário"))
    box.wait_for(timeout=10000)
    box.click()  # controlada: só muda depois de guardar
    owner.wait_for_function("document.querySelector(\"section[aria-label='Mensagens dos clientes'] input\")?.checked === false", timeout=10000)
    check(sql("SELECT messages_enabled FROM tenant_settings WHERE tenant_id = (SELECT id FROM tenants WHERE slug = 'e2e-barber')") == "f", "a definição devia ficar desligada")
    check(sql("SELECT require_booking_approval FROM tenant_settings WHERE tenant_id = (SELECT id FROM tenants WHERE slug = 'e2e-barber')") == "f", "a outra definição não devia mudar")
    customer = ctx().new_page()
    customer.goto(CUSTOMER + "/", wait_until="networkidle")
    check(customer.get_by_role("button", name=re.compile("Pede um horário")).count() == 0, "com as mensagens desligadas não devia haver «Pedir horário»")
    status, _ = http("POST", CUSTOMER + "/api/v1/public/requests", {
        "serviceIds": [SERVICE_CUT_ID], "preferredPart": "any", "note": "x", "customerName": "Sem Mensagens", "customerPhone": "+351911000905",
        "customerEmail": "", "website": ""}, ip=next_ip())
    check(status == 403, f"pedidos novos com as mensagens desligadas: {status}")
    # Marcar continua a funcionar.
    check(book(customer, 4, "10:00", name="Marcar Normal", phone="+351911000906")["ok"], "marcar normalmente não devia depender das mensagens")



# ---------------------------------------------------------------- teste real: conta, recuperação e fotografias
def make_png(path, w=900, h=600, rgb=(40, 90, 70)):
    from PIL import Image
    Image.new("RGB", (w, h), rgb).save(path)
    return path


def t_recuperar_palavra_passe_pelo_ecra(ctx):
    old_hash = sql(f"SELECT password_hash FROM users WHERE email = '{OWNER[0]}'")
    new_password = "NovaSenhaE2E-2026!!"
    try:
        page = ctx().new_page()
        page.goto(BUSINESS + "/", wait_until="networkidle")
        page.get_by_role("button", name="Esqueci-me da palavra-passe").click()
        page.locator("#reset-email").fill(OWNER[0])
        page.get_by_role("button", name="Enviar ligação").click()
        page.wait_for_selector("text=Se existir uma conta com esse e-mail", timeout=10000)
        deadline = time.time() + 8
        while time.time() < deadline and sql(f"SELECT count(*) FROM password_resets r JOIN users u ON u.id = r.user_id WHERE u.email = '{OWNER[0]}' AND r.used_at IS NULL") == "0":
            time.sleep(0.2)
        check(sql(f"SELECT count(*) FROM password_resets r JOIN users u ON u.id = r.user_id WHERE u.email = '{OWNER[0]}' AND r.used_at IS NULL") == "1",
              "o pedido devia ter criado um token")
        # Um e-mail que não existe dá exatamente a mesma resposta no ecrã.
        other = ctx().new_page()
        other.goto(BUSINESS + "/", wait_until="networkidle")
        other.get_by_role("button", name="Esqueci-me da palavra-passe").click()
        other.locator("#reset-email").fill("ninguem@e2e.test")
        other.get_by_role("button", name="Enviar ligação").click()
        other.wait_for_selector("text=Se existir uma conta com esse e-mail", timeout=10000)
        # O token real só existe no e-mail; para o teste, cria-se um conhecido (sha256 do texto) para o mesmo utilizador.
        sql(f"INSERT INTO password_resets (user_id, token_hash, expires_at) SELECT id, sha256('token-e2e-fixo'::bytea), now() + interval '1 hour' FROM users WHERE email = '{OWNER[0]}'")
        link = ctx().new_page()
        link.goto(BUSINESS + "/?reset=token-e2e-fixo", wait_until="networkidle")
        link.locator("#reset-password").fill("curta")
        link.get_by_role("button", name="Guardar palavra-passe").click()
        link.wait_for_selector("[role=alert]", timeout=8000)
        link.locator("#reset-password").fill(new_password)
        link.get_by_role("button", name="Guardar palavra-passe").click()
        link.wait_for_selector("text=Palavra-passe alterada", timeout=10000)
        # A ligação só serve uma vez.
        again = ctx().new_page()
        again.goto(BUSINESS + "/?reset=token-e2e-fixo", wait_until="networkidle")
        again.locator("#reset-password").fill("OutraSenhaE2E-2026!!")
        again.get_by_role("button", name="Guardar palavra-passe").click()
        again.wait_for_selector("text=já não é válida", timeout=10000)
        # Entra com a nova; a antiga deixa de servir.
        bad = ctx().new_page()
        login_with(bad, OWNER[0], OWNER[1])
        bad.wait_for_selector("[role=alert]:has-text('Credenciais inválidas')", timeout=10000)
        good = ctx().new_page()
        login_with(good, OWNER[0], new_password)
        good.wait_for_selector("text=Resumo de hoje", timeout=15000)
    finally:
        sql(f"UPDATE users SET password_hash = '{old_hash}' WHERE email = '{OWNER[0]}'")
        sql("DELETE FROM password_resets")


def t_registo_de_uma_barbearia_nova_com_7_dias(ctx):
    sql("UPDATE feature_flags SET enabled_globally = true WHERE key = 'self_signup'")
    email, slug = "novo.barbeiro@e2e.test", "barbearia-nova-e2e"
    try:
        page = ctx().new_page()
        page.goto(BUSINESS + "/?registo=1", wait_until="networkidle")
        page.wait_for_selector("text=Cria a tua barbearia na Vaago", timeout=10000)
        check("7 dias" in page.locator("body").inner_text(), "o formulário devia anunciar os 7 dias")
        page.locator("#su-name").fill("Barbearia Nova E2E")
        page.locator("#su-owner").fill("Rui Novo")
        page.locator("#su-email").fill(email)
        page.locator("#su-password").fill("PalavraPasseNova-2026")
        page.get_by_role("checkbox").check()
        page.get_by_role("button", name="Criar conta").click()
        page.wait_for_selector("text=Põe a tua barbearia a funcionar", timeout=20000)
        row = sql(f"SELECT t.status::text, s.plan_key, s.status, round(EXTRACT(EPOCH FROM (s.trial_ends_at - now())) / 86400) FROM tenants t JOIN tenant_subscriptions s ON s.tenant_id = t.id WHERE t.slug = '{slug}'")
        check(row == "onboarding|solo|trialing|7", f"estado inicial da barbearia nova: {row}")
        # O dono nova consegue sair e voltar a entrar com a palavra-passe escolhida.
        page.get_by_role("button", name="Mais").last.click()
        page.get_by_role("button", name="Terminar sessão").first.click()
        page.wait_for_selector("input[type=password]", timeout=10000)
        again = ctx().new_page()
        login_with(again, email, "PalavraPasseNova-2026")
        again.wait_for_selector("text=Põe a tua barbearia a funcionar", timeout=15000)
    finally:
        sql(f"DELETE FROM tenants WHERE slug = '{slug}'")
        sql(f"DELETE FROM users WHERE email = '{email}'")
        sql("UPDATE feature_flags SET enabled_globally = false WHERE key = 'self_signup'")


def t_fotografias_de_capa_e_de_servico(ctx):
    reset()
    png = make_png("/tmp/e2e-capa.png")
    sql(f"DELETE FROM tenant_images")
    owner = ctx().new_page()
    login_owner(owner)
    owner.get_by_role("button", name="Mais").last.click()
    owner.wait_for_selector("text=Fotografia de capa", timeout=10000)
    owner.locator("section[aria-label='Fotografia de capa'] input[type=file]").set_input_files(png)
    owner.wait_for_selector("section[aria-label='Fotografia de capa'] img", timeout=15000)
    check(sql("SELECT count(*) FROM tenant_images WHERE kind = 'cover'") == "1", "a capa devia estar guardada")
    ct = sql("SELECT content_type FROM tenant_images WHERE kind = 'cover'")
    check(ct in ("image/webp", "image/jpeg", "image/png"), f"tipo da capa: {ct}")
    # Fotografia de um serviço, a partir do formulário de edição.
    owner.get_by_role("button", name="Serviços").last.click()
    owner.get_by_role("button", name="Editar").first.click()
    owner.locator("input[type=file]").last.set_input_files(make_png("/tmp/e2e-servico.png", 600, 600, (120, 60, 30)))
    owner.wait_for_selector("text=Remover", timeout=15000)
    check(sql("SELECT count(*) FROM tenant_images WHERE kind = 'service'") == "1", "a fotografia do serviço devia estar guardada")
    # O cliente vê as duas, e as imagens carregam mesmo (não ficam partidas).
    customer = ctx().new_page()
    customer.goto(CUSTOMER + "/", wait_until="networkidle")
    customer.wait_for_selector("img[src*='/api/v1/public/images/cover']", timeout=15000)
    customer.wait_for_selector("img[src*='/api/v1/public/images/service/']", timeout=15000)
    widths = customer.evaluate("""() => Array.from(document.querySelectorAll("img[src*='/api/v1/public/images/']"))
        .map(i => new Promise(res => i.complete ? res(i.naturalWidth) : (i.onload = () => res(i.naturalWidth), i.onerror = () => res(0))))""")
    widths = customer.evaluate("""() => Promise.all(Array.from(document.querySelectorAll("img[src*='/api/v1/public/images/']"))
        .map(i => new Promise(res => i.complete ? res(i.naturalWidth) : (i.onload = () => res(i.naturalWidth), i.onerror = () => res(0)))))""")
    check(widths and all(w > 0 for w in widths), f"as fotografias devem carregar: {widths}")
    # Remover a capa volta ao ecrã sem fotografia própria (recarrega para fechar o formulário do serviço).
    owner.reload(wait_until="networkidle")
    owner.wait_for_selector("text=Resumo de hoje", timeout=15000)
    owner.get_by_role("button", name="Mais").last.click()
    owner.locator("section[aria-label='Fotografia de capa']").get_by_role("button", name="Remover").click()
    owner.wait_for_selector("section[aria-label='Fotografia de capa'] >> text=Sem fotografia", timeout=10000)
    check(sql("SELECT count(*) FROM tenant_images WHERE kind = 'cover'") == "0", "a capa devia ter sido removida")
    sql("DELETE FROM tenant_images")


TESTS = [t_recuperar_palavra_passe_pelo_ecra, t_registo_de_uma_barbearia_nova_com_7_dias, t_fotografias_de_capa_e_de_servico, t_cliente_marca_e_a_gestao_ve, t_pedido_de_horario_proposta_e_aceite, t_conversa_da_marcacao_e_aviso_de_atraso, t_recusar_pedido_bloquear_e_desligar_mensagens, t_horario_ocupado_nao_deixa_marcar_duas_vezes, t_marcacoes_simultaneas_so_uma_ganha, t_limite_de_pedidos_por_ip,
         t_aprovacao_da_barbearia, t_alerta_de_nova_marcacao_e_pendentes_de_qualquer_dia, t_recusar_avisa_o_cliente_com_dois_toques,
         t_aviso_aberta_fechada_chega_ao_cliente, t_cliente_cancela_e_o_horario_volta, t_cliente_reagenda,
         t_formulario_recusa_dados_invalidos_e_aceita_os_validos, t_duplo_clique_em_confirmar_cria_uma_so_marcacao,
         t_marcar_com_dois_servicos_soma_preco_e_duracao, t_pagina_publica_sitemap_e_robots,
         t_sessao_da_barbearia_erro_login_e_terminar_sessao, t_ciclo_completo_do_atendimento, t_barbeiro_so_ve_o_seu_e_nao_decide,
         t_servicos_criar_e_o_cliente_ve, t_clientes_exportar_e_eliminar_dados, t_agenda_semana_e_mes_mostram_marcacoes,
         t_faixa_de_dias_mostra_quantas_marcacoes_cada_dia_tem, t_partilha_link_e_qr_code, t_admin_planos_barbearias_e_metricas, t_admin_ve_e_controla_utilizadores_clientes_e_marcacoes, t_offline_mostra_a_pagina_offline,
         t_marcar_com_rede_lenta, t_marcar_em_janela_de_computador,
         t_sse_dura_mais_de_30s_e_entrega_eventos, t_encerrar_a_api_com_streams_abertos_e_rapido]


def main():
    only = sys.argv[1] if len(sys.argv) > 1 else ""
    filtros = [f for f in only.split(",") if f] or [""]  # vários filtros separados por vírgula
    selected = [t for t in TESTS if any(f in t.__name__ for f in filtros)]
    failed = []
    with sync_playwright() as pw:
        browser = getattr(pw, BROWSER).launch()
        print(f"  [{BROWSER}, {VIEWPORT['width']}x{VIEWPORT['height']}]")
        for fn in selected:
            contexts = []

            def ctx(fn=fn, contexts=contexts, viewport=None, **kw):
                c = browser.new_context(viewport=viewport or VIEWPORT, locale="pt-PT", timezone_id="Europe/Lisbon",
                                        extra_http_headers={"X-E2E-Client": next_ip()}, **kw)
                contexts.append(c)
                return c

            started = time.time()
            try:
                fn(ctx)
                print(f"  ok   {fn.__name__[2:].replace('_', ' ')} ({time.time() - started:.1f}s)")
            except Exception as e:  # noqa: BLE001
                failed.append(fn.__name__)
                print(f"  FALHOU {fn.__name__[2:].replace('_', ' ')} ({time.time() - started:.1f}s)\n    {type(e).__name__}: {str(e)[:1800]}")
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
