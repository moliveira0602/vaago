-- Contas de demonstração: sem palavra-passe utilizável, só entram pelo botão "Entrar na demonstração"
-- (e apenas quando a API corre com DEMO_MODE=true).
ALTER TABLE users ADD COLUMN IF NOT EXISTS is_demo boolean NOT NULL DEFAULT false;
