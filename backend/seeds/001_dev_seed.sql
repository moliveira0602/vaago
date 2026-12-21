-- 001_dev_seed.sql (APENAS DESENVOLVIMENTO — NUNCA EXECUTAR EM PRODUÇÃO)

INSERT INTO tenants (id, slug, name, status, timezone, locale, currency, phone_e164, email)
VALUES (
  '11111111-1111-1111-1111-111111111111',
  'barbearia-central',
  'Barbearia Central',
  'active',
  'Europe/Lisbon',
  'pt-PT',
  'EUR',
  '+351210000000',
  'ola@barbearia-central.localhost'
)
ON CONFLICT (slug) DO NOTHING;

INSERT INTO tenant_domains (tenant_id, domain, is_primary, verified_at)
VALUES (
  '11111111-1111-1111-1111-111111111111',
  'barbearia-central.localhost',
  true,
  now()
)
ON CONFLICT (domain) DO NOTHING;

INSERT INTO tenant_settings (tenant_id, cancellation_policy_text)
VALUES (
  '11111111-1111-1111-1111-111111111111',
  'Cancelamento gratuito até 2 horas antes do horário marcado.'
)
ON CONFLICT (tenant_id) DO NOTHING;

INSERT INTO tenant_branding (tenant_id)
VALUES ('11111111-1111-1111-1111-111111111111')
ON CONFLICT (tenant_id) DO NOTHING;

INSERT INTO locations (id, tenant_id, name, address_line1, city, postal_code, country_code)
VALUES (
  '22222222-2222-2222-2222-222222222222',
  '11111111-1111-1111-1111-111111111111',
  'Sede Chiado',
  'Rua Garrett, 48',
  'Lisboa',
  '1200-204',
  'PT'
)
ON CONFLICT DO NOTHING;

INSERT INTO professionals (id, tenant_id, location_id, name, specialty, sort_order)
VALUES
  ('33333333-3333-3333-3333-333333333331', '11111111-1111-1111-1111-111111111111', '22222222-2222-2222-2222-222222222222', 'João Silva', 'Corte Clássico & Fade', 1),
  ('33333333-3333-3333-3333-333333333332', '11111111-1111-1111-1111-111111111111', '22222222-2222-2222-2222-222222222222', 'Tiago Costa', 'Barba & Navalha', 2)
ON CONFLICT DO NOTHING;

INSERT INTO services (id, tenant_id, name, description, duration_minutes, buffer_after_minutes, price_cents, sort_order)
VALUES
  ('44444444-4444-4444-4444-444444444441', '11111111-1111-1111-1111-111111111111', 'Corte de Cabelo', 'Corte personalizado com lavagem e finalização.', 30, 5, 1800, 1),
  ('44444444-4444-4444-4444-444444444442', '11111111-1111-1111-1111-111111111111', 'Barba Completa', 'Aparo, navalha e toalha quente.', 30, 5, 1500, 2),
  ('44444444-4444-4444-4444-444444444443', '11111111-1111-1111-1111-111111111111', 'Corte + Barba', 'Experiência completa de cabelo e barba.', 60, 5, 3000, 3)
ON CONFLICT DO NOTHING;

INSERT INTO professional_services (tenant_id, professional_id, service_id)
SELECT '11111111-1111-1111-1111-111111111111', p.id, s.id
FROM professionals p
CROSS JOIN services s
WHERE p.tenant_id = '11111111-1111-1111-1111-111111111111'
  AND s.tenant_id = '11111111-1111-1111-1111-111111111111'
ON CONFLICT DO NOTHING;

-- Horário padrão Segunda (1) a Sábado (6): 09:00 - 19:00
INSERT INTO working_hours (tenant_id, professional_id, day_of_week, start_time, end_time)
SELECT '11111111-1111-1111-1111-111111111111', p.id, d.dow, '09:00'::time, '19:00'::time
FROM professionals p
CROSS JOIN (VALUES (1),(2),(3),(4),(5),(6)) AS d(dow)
WHERE p.tenant_id = '11111111-1111-1111-1111-111111111111'
ON CONFLICT DO NOTHING;
