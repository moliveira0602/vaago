-- Barbearia de testes E2E: um profissional, dois serviços, aberta todos os dias das 09:00 às 17:00,
-- sem antecedência mínima. O dono é criado pelo `bootstrap` (ver run.sh).
INSERT INTO tenant_settings (tenant_id, min_advance_minutes, max_advance_days, slot_interval_minutes, cancellation_notice_hours)
SELECT id, 0, 30, 30, 2 FROM tenants WHERE slug = 'e2e-barber'
ON CONFLICT (tenant_id) DO UPDATE SET min_advance_minutes = 0, max_advance_days = 30, slot_interval_minutes = 30, cancellation_notice_hours = 2, require_booking_approval = false;

INSERT INTO professionals (id, tenant_id, name)
SELECT '11111111-1111-4111-8111-111111111111', id, 'Rui Barbeiro' FROM tenants WHERE slug = 'e2e-barber'
ON CONFLICT (id) DO NOTHING;

INSERT INTO services (id, tenant_id, name, duration_minutes, price_cents)
SELECT '22222222-2222-4222-8222-222222222222', id, 'Corte clássico', 30, 1800 FROM tenants WHERE slug = 'e2e-barber'
ON CONFLICT (id) DO NOTHING;
INSERT INTO services (id, tenant_id, name, duration_minutes, price_cents)
SELECT '33333333-3333-4333-8333-333333333333', id, 'Barba', 30, 1200 FROM tenants WHERE slug = 'e2e-barber'
ON CONFLICT (id) DO NOTHING;

INSERT INTO professional_services (tenant_id, professional_id, service_id)
SELECT t.id, '11111111-1111-4111-8111-111111111111', s FROM tenants t, unnest(ARRAY['22222222-2222-4222-8222-222222222222','33333333-3333-4333-8333-333333333333']::uuid[]) s
WHERE t.slug = 'e2e-barber' ON CONFLICT DO NOTHING;

INSERT INTO working_hours (tenant_id, professional_id, day_of_week, start_time, end_time)
SELECT t.id, '11111111-1111-4111-8111-111111111111', d, '09:00', '17:00' FROM tenants t, generate_series(0, 6) d
WHERE t.slug = 'e2e-barber'
AND NOT EXISTS (SELECT 1 FROM working_hours w WHERE w.tenant_id = t.id AND w.day_of_week = d);
