# Design System

> **Nota de referência visual**: A referência `image.png` foi acrescentada posteriormente. Os três primeiros ecrãs da Customer PWA seguem essa imagem, incluindo o acento laranja `#FF6B2C`. Os restantes passos e os tokens partilhados ainda usam a paleta base verde; a unificação visual e a adaptação da referência ao branding de cada tenant continuam pendentes.

> **Marca Vaago (21/12/2026)**: o brandkit está em `vaago-brandkit/` e foi aplicado a todas as apps. Cores: Forest `#142C24` (primária, tinta, botões, texto), Lime `#D6FA53` (acento: seleção, item ativo, chips, ícones sobre Forest; texto sobre Lime é sempre Forest), Ivory `#F7F7F2` (fundo). Fonte: Plus Jakarta Sans (`--font-jakarta` via `next/font`, `--font-sans`). Tokens em `packages/design-tokens/tokens.css` (`--color-accent`, `--color-on-accent`, `--color-ink`). Logos em `public/brand/` e ícones/favicon em `public/icons/` de cada app; componente `VaagoLogo` em `@vaggo/ui`. Botões: `primary` (Forest) e `accent` (Lime, para usar sobre fundos Forest). Cada barbearia pode sobrepor as cores via `tenant_branding` (migração 000011 migra as antigas para a paleta Vaago). A nota de referência laranja abaixo é histórica e já não se aplica.


## Direção Artística

Fusão equilibrada entre **Apple Human Interface Guidelines** e **Material Design**:
- Aparência de aplicação nativa instalada, nunca de website responsivo comprimido.
- Superfícies limpas (`#F7F7F5` / `#FFFFFF`), acento verde profundo (`#124D40`), sem gradientes excessivos, sem neon, sem glassmorphism exagerado e sem emojis estruturais.
- Respeito obrigatório por `safe-area-inset-*` (notch / Dynamic Island) e `prefers-reduced-motion`.

## Paleta de Cores (Light & Dark Mode)

| Token | Light | Dark | Utilização |
|---|---|---|---|
| `--color-primary` | `#124D40` | `#2E8B75` | Ações principais, seleção ativa |
| `--color-primary-dark` | `#0B362D` | `#1E6B59` | Estado pressed / hover |
| `--color-primary-light` | `#E5EFE8` | `#132B25` | Fundos de destaque suave |
| `--color-background` | `#F7F7F5` | `#0F1110` | Fundo global da aplicação |
| `--color-surface` | `#FFFFFF` | `#181B19` | Cartões, sheets, cabeçalhos |
| `--color-surface-secondary` | `#F0F1EE` | `#222624` | Inputs, chips inativos, superfícies secundárias |
| `--color-text-primary` | `#171917` | `#F3F4F2` | Títulos e texto principal |
| `--color-text-secondary` | `#717671` | `#9CA39C` | Metadados, legendas, subtítulos |
| `--color-border` | `#E3E5E1` | `#2C312E` | Divisórias subtis |
| `--color-success` | `#27864A` | `#39A862` | Confirmações e estados disponíveis |
| `--color-warning` | `#D99A36` | `#E5AD4B` | Avisos e atrasos |
| `--color-error` | `#C94C4C` | `#E06666` | Erros e cancelamentos |

### Conformidade WCAG 2.2 AA
- `#171917` sobre `#FFFFFF` e `#F7F7F5` apresenta contraste > 15:1.
- `#FFFFFF` sobre `#124D40` apresenta contraste > 9.5:1.
- A personalização por estabelecimento valida automaticamente o rácio de contraste mínimo de `4.5:1` para texto normal e `3:1` para elementos de UI.

## Tipografia & Ergonomia Tátil

- **Font stack**: `"Plus Jakarta Sans", system-ui, sans-serif` (Tabular numbers `font-variant-numeric: tabular-nums` para horários e preços).
- **Botões principais**: altura entre `48px` e `56px`, raio `14px`.
- **Área mínima de toque**: `44px × 44px` em todos os controlos interativos.
- **Componentes base** (`packages/ui`): `Button`, `BottomNav`, `BottomSheet`, `Header`, `SegmentedControl`, `TimeSlotChip`, `Avatar`, `StatusBadge`, `Skeleton`, `EmptyState`, `Toast`.
