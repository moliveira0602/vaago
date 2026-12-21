-- Marca Vaago: Forest #142C24, Lime #D6FA53, Ivory #F7F7F2.
-- Só atualiza barbearias que ainda têm as cores por omissão antigas (laranja ou verde inicial).
ALTER TABLE tenant_branding
  ALTER COLUMN primary_color SET DEFAULT '#142C24',
  ALTER COLUMN primary_dark_color SET DEFAULT '#0D1F19',
  ALTER COLUMN primary_light_color SET DEFAULT '#E6EEE3',
  ALTER COLUMN background_color SET DEFAULT '#F7F7F2',
  ALTER COLUMN surface_color SET DEFAULT '#FFFFFF';

UPDATE tenant_branding
SET primary_color = '#142C24', primary_dark_color = '#0D1F19', primary_light_color = '#E6EEE3',
    background_color = '#F7F7F2', surface_color = '#FFFFFF', updated_at = now()
WHERE upper(primary_color) IN ('#FF6B2C', '#124D40');
