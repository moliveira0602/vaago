-- 000002_tenants_and_branding.up.sql
CREATE TABLE IF NOT EXISTS tenants (
  id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  slug TEXT NOT NULL UNIQUE CHECK (slug ~ '^[a-z0-9][a-z0-9-]{1,61}[a-z0-9]$'),
  name TEXT NOT NULL,
  status tenant_status NOT NULL DEFAULT 'onboarding',
  timezone TEXT NOT NULL DEFAULT 'Europe/Lisbon',
  locale TEXT NOT NULL DEFAULT 'pt-PT',
  currency CHAR(3) NOT NULL DEFAULT 'EUR',
  phone_e164 TEXT,
  email TEXT,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS tenant_domains (
  id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  tenant_id UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
  domain TEXT NOT NULL UNIQUE,
  is_primary BOOLEAN NOT NULL DEFAULT false,
  verified_at TIMESTAMPTZ,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_tenant_domains_tenant ON tenant_domains(tenant_id);

CREATE TABLE IF NOT EXISTS tenant_settings (
  tenant_id UUID PRIMARY KEY REFERENCES tenants(id) ON DELETE CASCADE,
  min_advance_minutes INTEGER NOT NULL DEFAULT 30 CHECK (min_advance_minutes >= 0),
  max_advance_days INTEGER NOT NULL DEFAULT 30 CHECK (max_advance_days BETWEEN 1 AND 365),
  slot_interval_minutes INTEGER NOT NULL DEFAULT 15 CHECK (slot_interval_minutes IN (5, 10, 15, 20, 30, 60)),
  allow_multi_service BOOLEAN NOT NULL DEFAULT true,
  cancellation_notice_hours INTEGER NOT NULL DEFAULT 2 CHECK (cancellation_notice_hours >= 0),
  cancellation_policy_text TEXT,
  privacy_policy_url TEXT,
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS tenant_branding (
  tenant_id UUID PRIMARY KEY REFERENCES tenants(id) ON DELETE CASCADE,
  logo_url TEXT,
  cover_photo_url TEXT,
  primary_color CHAR(7) NOT NULL DEFAULT '#124D40' CHECK (primary_color ~ '^#[0-9A-Fa-f]{6}$'),
  primary_dark_color CHAR(7) NOT NULL DEFAULT '#0B362D' CHECK (primary_dark_color ~ '^#[0-9A-Fa-f]{6}$'),
  primary_light_color CHAR(7) NOT NULL DEFAULT '#E5EFE8' CHECK (primary_light_color ~ '^#[0-9A-Fa-f]{6}$'),
  background_color CHAR(7) NOT NULL DEFAULT '#F7F7F5' CHECK (background_color ~ '^#[0-9A-Fa-f]{6}$'),
  surface_color CHAR(7) NOT NULL DEFAULT '#FFFFFF' CHECK (surface_color ~ '^#[0-9A-Fa-f]{6}$'),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
