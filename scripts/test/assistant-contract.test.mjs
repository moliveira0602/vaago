// Testes do contrato da API do assistente (Emma). O contrato é só desenho: nada está implementado.
// Verifica que o ficheiro é coerente, que cada referência ao backend é real, e que ninguém liga
// uma integração incompleta sem rever o contrato. Executar: pnpm test:pwa
import { test } from "node:test";
import assert from "node:assert/strict";
import { existsSync, readFileSync, readdirSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { dirname, join } from "node:path";

const ROOT = join(dirname(fileURLToPath(import.meta.url)), "../..");
const read = (p) => readFileSync(join(ROOT, p), "utf8");
const spec = JSON.parse(read("docs/api/assistant-v1.openapi.json"));

const operations = [];
for (const [path, item] of Object.entries(spec.paths)) {
  for (const [method, op] of Object.entries(item)) operations.push({ path, method, op });
}
const byId = Object.fromEntries(operations.map((o) => [o.op.operationId, o]));
const allGo = () => {
  const out = [];
  const walk = (dir) => {
    for (const e of readdirSync(join(ROOT, dir), { withFileTypes: true })) {
      if (e.isDirectory()) walk(join(dir, e.name));
      else if (e.name.endsWith(".go") && !e.name.endsWith("_test.go")) out.push([join(dir, e.name), read(join(dir, e.name))]);
    }
  };
  walk("backend/internal");
  return out;
};
const migrations = () => readdirSync(join(ROOT, "backend/migrations")).filter((f) => f.endsWith(".up.sql")).map((f) => read(`backend/migrations/${f}`)).join("\n");

function resolve(ref) {
  assert.ok(ref.startsWith("#/"), `referência externa não suportada: ${ref}`);
  return ref.slice(2).split("/").reduce((node, key) => {
    assert.ok(node && key in node, `referência por resolver: ${ref}`);
    return node[key];
  }, spec);
}

test("contrato: cabeçalho, versão e estado «não implementado»", () => {
  assert.match(spec.openapi, /^3\.1\./);
  assert.match(spec.info.version, /^1\.\d+\.\d+$/);
  assert.equal(spec.info["x-contract-status"], "draft-not-implemented");
  assert.ok(spec.servers.every((s) => s.url.endsWith("/assistant/v1")), "a versão maior está no caminho");
  assert.ok(spec.info["x-go-live-requirements"].length >= 8, "requisitos para produção documentados");
  assert.ok(spec.security.some((s) => "integrationKey" in s), "chave de integração por defeito");
});

test("contrato: todas as referências $ref resolvem", () => {
  let refs = 0;
  (function walk(node) {
    if (Array.isArray(node)) return node.forEach(walk);
    if (node && typeof node === "object") {
      if (typeof node.$ref === "string") { refs++; resolve(node.$ref); }
      Object.values(node).forEach(walk);
    }
  })(spec);
  assert.ok(refs > 30, `só ${refs} referências?`);
});

test("contrato: operações completas, únicas e com os erros comuns", () => {
  assert.equal(new Set(operations.map((o) => o.op.operationId)).size, operations.length, "operationId únicos");
  for (const { path, method, op } of operations) {
    const id = `${method.toUpperCase()} ${path}`;
    assert.ok(op.operationId && op.summary && op.description, `${id}: sem descrição`);
    assert.ok(op.security?.length, `${id}: sem segurança`);
    assert.ok(["reuses-existing-logic", "new"].includes(op["x-implementation-status"]), `${id}: estado de implementação`);
    assert.ok(Array.isArray(op["x-backend-reference"]) && op["x-backend-reference"].length > 0, `${id}: sem referência ao backend`);
    for (const code of ["401", "403", "429"]) assert.ok(op.responses[code], `${id}: falta ${code}`);
    for (const [code, r] of Object.entries(op.responses)) {
      if (Number(code) >= 400) {
        const target = r.$ref ? resolve(r.$ref) : r;
        assert.ok(target.content?.["application/problem+json"], `${id} ${code}: erros em problem+json`);
      }
    }
  }
});

test("contrato: toda a escrita é idempotente e exige a confirmação do cliente", () => {
  for (const id of ["createBooking", "cancelBooking", "rescheduleBooking", "createHandoff"]) {
    const { op } = byId[id];
    const params = (op.parameters ?? []).map((p) => (p.$ref ? resolve(p.$ref) : p));
    const key = params.find((p) => p.name === "Idempotency-Key");
    assert.ok(key?.required && key.in === "header", `${id}: Idempotency-Key obrigatório`);
  }
  for (const id of ["createBooking", "cancelBooking", "rescheduleBooking"]) {
    const schema = resolve(byId[id].op.requestBody.content["application/json"].schema.$ref);
    assert.ok(schema.required.includes("confirmation"), `${id}: exige confirmation`);
  }
  const confirmation = spec.components.schemas.Confirmation;
  for (const f of ["digest", "confirmedAt", "channel"]) assert.ok(confirmation.required.includes(f), `Confirmation.${f}`);
  assert.ok(resolve(byId.rescheduleBooking.op.requestBody.content["application/json"].schema.$ref).required.includes("expectedVersion"), "reagendar exige a versão esperada");
  // propor nunca grava: não pede chave de idempotência nem devolve uma marcação
  assert.equal(byId.createBookingProposal.op.responses["200"].content["application/json"].schema.$ref, "#/components/schemas/BookingProposal");
  assert.equal(spec.components.schemas.CreateBookingRequest.properties.marketingOptIn.default, false, "marketing nunca por omissão");
});

test("contrato: ver ou alterar marcações exige sessão de cliente verificada", () => {
  for (const id of ["listCustomerBookings", "getBooking", "cancelBooking", "rescheduleBooking"]) {
    assert.ok(byId[id].op.security.every((s) => "customerSession" in s && "integrationKey" in s), `${id}: precisa de chave e de sessão`);
  }
  for (const id of ["getShop", "listServices", "listProfessionals", "getAvailability", "createBookingProposal", "createBooking", "createIdentityChallenge", "verifyIdentity", "createHandoff"]) {
    assert.ok(byId[id].op.security.every((s) => !("customerSession" in s)), `${id}: não devia exigir sessão`);
  }
  const { integrationKey, customerSession } = spec.components.securitySchemes;
  assert.deepEqual([integrationKey.type, integrationKey.scheme], ["http", "bearer"]);
  assert.deepEqual([customerSession.type, customerSession.in, customerSession.name], ["apiKey", "header", "X-Customer-Session"]);
  assert.ok(spec.components.schemas.CustomerSession.properties.expiresInSeconds.maximum <= 900, "sessão até 15 min");
  assert.equal(spec.components.schemas.IdentityVerifyRequest.properties.code.pattern, "^\\d{6}$");
});

test("contrato: respostas públicas e de marcação não expõem dados de clientes", () => {
  const forbidden = ["customer", "customerName", "customerPhone", "email", "notes", "fullName", "marketingOptIn"];
  const reach = (schema, seen = new Set()) => {
    const names = new Set();
    (function walk(n) {
      if (Array.isArray(n)) return n.forEach(walk);
      if (!n || typeof n !== "object") return;
      if (n.$ref) { if (seen.has(n.$ref)) return; seen.add(n.$ref); return walk(resolve(n.$ref)); }
      if (n.properties) for (const [k, v] of Object.entries(n.properties)) { names.add(k); walk(v); }
      for (const k of ["items", "allOf", "oneOf", "anyOf"]) if (n[k]) walk(n[k]);
    })(schema);
    return names;
  };
  for (const id of ["getShop", "listServices", "listProfessionals", "getAvailability", "createBookingProposal", "createBooking", "getBooking", "listCustomerBookings"]) {
    const res = byId[id].op.responses[byId[id].op.responses["201"] ? "201" : "200"].content["application/json"].schema;
    const names = reach(res);
    for (const f of forbidden) assert.ok(!names.has(f), `${id}: a resposta expõe «${f}»`);
  }
});

test("contrato: limites de segurança e de dados", () => {
  const s = spec.components.schemas;
  assert.ok(s.HandoffRequest.properties.summary.maxLength <= 500, "resumo do encaminhamento curto");
  assert.match(s.HandoffRequest.properties.summary.description, /categorias especiais/);
  assert.ok(s.HandoffRequest.properties.reason.enum.includes("health_or_allergy"));
  assert.ok(s.BookingProposalRequest.properties.serviceIds.maxItems <= 5);
  assert.match(s.CustomerContact.properties.phone.pattern, /\+\[1-9\]/);
  assert.ok(s.Problem.properties.code.enum.includes("slot_unavailable") && s.Problem.properties.code.enum.includes("version_conflict"));
  for (const f of ["code", "status", "title"]) assert.ok(s.Problem.required.includes(f));
  assert.equal(s.Money.properties.currency.const, "EUR");
});

test("contrato: cada referência ao backend existe de facto", () => {
  const go = allGo();
  const sql = migrations();
  const packages = readdirSync(join(ROOT, "backend/internal"));
  for (const { op } of operations) {
    for (const entry of op["x-backend-reference"]) {
      const token = entry.replace(/\(.*$/, "").trim();
      if (/^tabela nova:/.test(token)) continue;
      if (/^[a-z]+\.([A-Za-z]+\.)?[A-Za-z]+$/.test(token)) {
        const [pkg, ...rest] = token.split(".");
        assert.ok(packages.includes(pkg), `${op.operationId}: pacote «${pkg}» não existe`);
        const name = rest.at(-1);
        const inPkg = go.filter(([f]) => f.startsWith(`backend/internal/${pkg}/`));
        const re = new RegExp(`func (\\(\\w+ \\*?\\w+\\) )?${name}\\(`);
        assert.ok(inPkg.some(([, src]) => re.test(src)), `${op.operationId}: ${token} não existe no backend`);
      } else if (packages.includes(token)) {
        // só o pacote
      } else if (/^[a-z_]+$/.test(token)) {
        assert.ok(new RegExp(`\\b${token}\\b`).test(sql), `${op.operationId}: «${token}» não existe nas migrações`);
      } else {
        assert.fail(`${op.operationId}: referência não reconhecida «${entry}»`);
      }
    }
  }
});

test("contrato: os nomes dos campos coincidem com os do backend atual", () => {
  const bookings = read("backend/internal/bookings/service.go");
  for (const tag of ["serviceIds", "professionalId", "startsAt"]) {
    assert.match(bookings, new RegExp(`json:"${tag}"`), `backend sem ${tag}`);
    assert.ok(tag in spec.components.schemas.BookingProposalRequest.properties, `contrato sem ${tag}`);
  }
  assert.match(read("backend/internal/bookings/reschedule.go"), /json:"expectedVersion"/);
  assert.ok("expectedVersion" in spec.components.schemas.RescheduleBookingRequest.properties);
  const handlers = read("backend/internal/bookings/handlers.go");
  const query = Object.fromEntries(byId.getAvailability.op.parameters.map((p) => [p.name, p]));
  for (const name of ["date", "serviceIds", "professionalId"]) {
    assert.match(handlers, new RegExp(`Query\\(\\)\\.Get\\("${name}"\\)`), `backend sem o parâmetro ${name}`);
    assert.ok(query[name], `contrato sem o parâmetro ${name}`);
  }
  const statuses = spec.components.schemas.Booking.properties.status.enum;
  const states = read("backend/migrations/000001_extensions_and_types.up.sql");
  for (const s of statuses) assert.ok(states.includes(`'${s}'`), `estado «${s}» não existe na base de dados`);
});

test("contrato: continua só desenho — nenhuma rota nem tabela do assistente foi ligada", () => {
  // Se estás a implementar a Emma: remove este teste, depois de rever o contrato e os requisitos de produção.
  assert.ok(!/\/assistant/.test(read("backend/cmd/api/main.go")), "há uma rota /assistant no servidor: implementação incompleta sem rever o contrato");
  assert.ok(!/assistant_(proposals|handoffs|keys|sessions|idempotency)/.test(migrations()), "há tabelas do assistente nas migrações");
});

test("contrato: o documento explica o estado e liga ao ficheiro", () => {
  const doc = read("docs/ASSISTENTE_EMMA.md");
  assert.match(doc, /Nada disto está implementado/);
  assert.match(doc, /assistant-v1\.openapi\.json/);
  assert.ok(existsSync(join(ROOT, "docs/api/assistant-v1.openapi.json")));
  for (const topic of ["Propor, confirmar, gravar", "Idempotência", "Identidade antes de dados", "RGPD"]) assert.ok(doc.includes(topic), `doc sem «${topic}»`);
});
