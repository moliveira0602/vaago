# Vaago · Site público

Site de apresentação do **Vaago**, a plataforma de marcações, clientes e gestão para barbearias.
Este repositório contém a **home** (`/`) e a **apresentação do projeto** (`/pitch/`), ambas estáticas (HTML, CSS e JavaScript).

> **O teu tempo. À tua maneira.**

## Conteúdo

| Caminho | Descrição |
| --- | --- |
| `/` | Home comercial: hero, duas experiências (cliente e barbearia), funcionalidades, como funciona, perguntas frequentes e rodapé. |
| `/pitch/` | Apresentação do projeto para a equipa: objetivo, produto, comparação com o mercado e roadmap. |

Ambas as páginas têm `noindex, nofollow`.

## Estrutura

```
.
├── index.html          Home
├── style.css           Estilos da home
├── script.js           Menu mobile e preloader (fallback)
├── favicon.ico
├── assets/
│   ├── motion.js       Animações (GSAP + Framer Motion) e scroll suave
│   ├── vendor/         gsap, ScrollTrigger e motion (Framer Motion)
│   └── *.webp, *.svg   Imagens, mockups e logótipos
└── pitch/
    ├── index.html      Apresentação do projeto
    └── assets/         Capturas e scripts da apresentação
```

## Stack

- HTML, CSS e JavaScript, sem passo de build.
- [GSAP](https://gsap.com) e ScrollTrigger para a entrada do hero, parallax e barra de progresso.
- [Motion](https://motion.dev) (Framer Motion) para reveals, microinterações e a FAQ.
- Plus Jakarta Sans (Google Fonts).

## Identidade

| Token | Valor |
| --- | --- |
| Forest | `#142C24` |
| Lime | `#D6FA53` |
| Ivory | `#F7F7F2` |

## Acessibilidade e desempenho

- Contraste verificado nos textos e ícones principais.
- Respeita `prefers-reduced-motion`: sem animações nem preloader.
- O scroll suave só se aplica a rato e trackpad; em ecrãs táteis mantém-se o nativo.
- Se os scripts falharem, a página fica visível ao fim de 6 segundos.

## Desenvolvimento local

Não há dependências. Serve a pasta com qualquer servidor estático:

```bash
python3 -m http.server 4000
# http://localhost:4000/        home
# http://localhost:4000/pitch/  apresentação
```

## Publicação

O ficheiro `.htaccess` define os cabeçalhos de segurança (CSP, HSTS, nosniff, X-Frame-Options). No servidor, o `.htaccess` da raiz já tem um bloco gerado pelo cPanel: acrescenta-se este bloco ao existente em vez de o substituir.

Os ficheiros são copiados para a raiz web do domínio `vaago.online`, mantendo a estrutura:
`index.html`, `style.css`, `script.js`, `favicon.ico` e `assets/` na raiz, e `pitch/` numa subpasta.
Os caminhos dos recursos são absolutos (`/assets/...` e `/pitch/assets/...`), por isso o site tem de ser servido na raiz do domínio.

## Aplicações

| Aplicação | Endereço |
| --- | --- |
| App do cliente | https://barbearia-central.vaago.online |
| Gestão da barbearia | https://app.vaago.online |

## Direitos

© 2026 Vaago. Todos os direitos reservados.
