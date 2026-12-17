<p>
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="web/static/brand/gcg-logo-dark.svg">
    <source media="(prefers-color-scheme: light)" srcset="web/static/brand/gcg-logo-light.svg">
    <img alt="Go Content Go!" src="web/static/brand/gcg-logo-light.svg" width="390">
  </picture>
</p>

# 🚀 Go Content Go!

> An ultra-fast, single-binary CMS powered by Go and SQLite. Built for high performance, zero-setup deployments, and seamless hybrid support (Monolith & Headless).

[![License](https://img.shields.io/badge/license-Apache%202.0-blue.svg)](LICENSE)
[![Go Version](https://img.shields.io/badge/go-%3E%3D1.23-blue)](https://golang.org/)

**Go Content Go! (`gcg`)** é um CMS moderno desenvolvido para ser a alternativa leve, segura e instantânea ao WordPress — dev-first, híbrido (SSR + Headless API) e pronto para fluxos com IA. Esqueça o overhead de servidores PHP, bancos de dados complexos e centenas de plugins inchados: aqui tudo roda em um único binário compilado (`gcg`).

## Início rápido com o binário `gcg`

Compile ou baixe o binário da sua plataforma (`make build` gera `dist/gcg-<os>-<arch>` e `dist/SHA256SUMS.txt`):

```sh
# Subir o servidor HTTP (padrão na porta :8080)
./gcg
# ou explicitamente com flags:
./gcg serve --addr :8080 --db data/go-content-go.db
```

### Subcomandos operacionais do CLI (`gcg`)

```sh
./gcg serve [--addr :8080]               # Inicia o servidor HTTP (padrão sem subcomando)
./gcg version                            # Exibe a versão compilada do binário
./gcg backup [--db ... --backups ...]    # Executa hot backup imediato do SQLite + retenção
./gcg reset-password --user admin        # Redefine senha e revoga sessões ativas do usuário
./gcg disable-2fa --user admin           # Recuperação de emergência: desativa 2FA (TOTP + recovery codes)
./gcg mcp [--db data/go-content-go.db]   # Inicia o MCP Server embutido via stdio para agentes de IA
./gcg help                               # Exibe ajuda e variáveis de ambiente
```

### Recursos AI-Native, SEO/GEO & Headless (v4.0)

- **`/llms.txt` e `/llms-full.txt` + GEO**: índice estruturado em Markdown para consumo por LLMs com autodiscovery no `<head>` (`rel="alternate" type="text/markdown"`), além de SEO on-page no editor (palavra-chave foco, densidade, prévia SERP e auto-preenchimento) e marcação GEO de localização (`geo.region`, `geo.placename`, `geo.position`, `LocalBusiness`/`GeoCoordinates`).
- **MCP Server v2 embutido (`gcg mcp` e `POST /mcp`)**: 17 ferramentas nativas para agentes de IA (Claude, Cursor, Antigravity) lerem e gerenciarem conteúdo, páginas, categorias, menus, configurações, **upload/gestão de mídia** e **layouts do Visual Page Builder**, local via SQLite (`gcg mcp --db data/go-content-go.db`) ou remoto via HTTPS (`POST https://seu-site.com/mcp` ou `gcg mcp --url https://seu-site.com --api-key gcg_...`).
- **Headless REST API v1 + OpenAPI 3.1**: leitura pública e escrita autenticada via `X-API-Key: gcg_...` / `Authorization: Bearer gcg_...` para `/api/v1/posts`, `/pages`, `/categories`, `/media` (`multipart/form-data` ou JSON base64) e `/builder/layouts`, com spec em `/api/v1/openapi.json` e referência em `/api/v1/docs`.
- **Webhooks de Conteúdo v2**: eventos `post.published`, `post.updated`, `post.deleted`, `page.*` (inclusive em publicações agendadas via `scheduled_at`), assinatura HMAC-SHA256 (`X-GCG-Signature`), proteção SSRF e botão **"Enviar teste"** em `/admin/settings`.
- **Editorial moderno**: Markdown com suporte a **tabelas GFM**, Page Builder visual, cabeçalhos/rodapés globais e plugins Lua de referência em `examples/plugins/`.

Todas as configurações podem ser definidas via flags, `.env` ou variáveis curtas `GCG_*` (`GCG_ADDR`, `GCG_PORT`, `GCG_DATA_DIR`, `GCG_DB`, `GCG_UPLOADS`, `GCG_BACKUPS`, `GCG_BACKUP_RETENTION`, `GCG_THEMES`, `GCG_PLUGINS`, `GCG_API_RATE_LIMIT`, `GCG_TRUSTED_PROXIES`). As variáveis legadas `GO_CONTENT_GO_*` continuam 100% compatíveis.

## Docker (Volume Único & 1-Clique)

Para produção sem precisar clonar/compilar o repositório, use o `compose.yaml` enxuto apontando diretamente para `ghcr.io/luw17/go-content-go:latest`:

```sh
docker compose -f compose.yaml up -d
```

Ou, para build local a partir do código-fonte:

```sh
docker compose up -d --build
```

Abra `http://localhost:8080/admin/setup` — a URL pública do site (`site_url`) já vem detectada automaticamente a partir do domínio/esquema da requisição. Todo o estado (banco SQLite, uploads, backups, temas e plugins) fica unificado em um único volume `/app/data` via `GCG_DATA_DIR=/app/data`. Os temas oficiais `default` e `editorial` ficam embutidos no binário.
IDs no volume são ignoradas para que uma atualização do CMS atualize os temas.
Para manter uma versão alternativa, instale-a com outro identificador, como
`default-antigo`. Temas personalizados e plugins Alpha podem ser instalados em
**Aparência → Instalar tema** e **Plugins → Instalar plugin**, ou colocados nos
respectivos volumes em `/app/themes/<id>` e `/app/plugins/<id>`.

O painel aceita pacotes ZIP de até 20 MB. Temas devem conter `index.html`,
`single.html`, `page.html`, `404.html` e `style.css`; `theme.json` é opcional.
Plugins devem conter um `plugin.json` válido e o script Lua declarado no
manifesto. Plugins instalados ficam inativos até serem ativados no painel.
Arquivos ZIP são extraídos em staging, validados antes da publicação e
rejeitados se contiverem caminhos de traversal, links simbólicos ou tipos
especiais.

## Segurança e limites

O painel limita tentativas de login a cinco por minuto por endereço IP e
bloqueia novas tentativas por 15 minutos após cinco falhas. Uploads de mídia,
temas e plugins compartilham um limite de 10 requisições por minuto e por IP.
A API REST aceita 60 requisições por minuto por IP por padrão; ajuste com
`GCG_API_RATE_LIMIT` (ou `GO_CONTENT_GO_API_RATE_LIMIT`, de 1 a 10000) ou com a flag
`--api-rate-limit`. Os limites são mantidos em memória por processo.

O painel também aplica tokens CSRF em todos os métodos que alteram dados,
cookies `HttpOnly` e `SameSite=Strict`, rotação de sessão após autenticação,
senhas bcrypt com custo 12 (hashes antigos são atualizados no próximo login),
política CSP e cabeçalhos anti-clickjacking/MIME sniffing. O SQLite local usa
permissão `0600`; a pasta de uploads usa `0755`, e arquivos internos não são
servidos por rotas HTTP.

Para publicar no Dokploy, conecte o repositório e use o `Dockerfile` ou
`compose.yaml`. Se configurar volumes pela interface do Dokploy, use os mesmos
caminhos de destino: `/app/data`, `/app/uploads`, `/app/backups`, `/app/themes`
e `/app/plugins`. O volume `/app/themes` pode permanecer montado; os temas
oficiais são servidos do binário e os temas personalizados continuam no volume.

## Configurações do site

Em `/admin/settings`, administradores podem configurar o título, a descrição
curta e o logotipo do site. A biblioteca de mídias fornece as imagens elegíveis
para o logotipo. Também é possível escolher entre listar posts publicados ou
exibir uma página publicada como página inicial, além de personalizar os títulos
de introdução e da seção de posts do tema padrão.

As opções são persistidas na tabela `options` do SQLite. Se a página inicial
configurada deixar de estar disponível, a home volta à lista de posts publicados.
O CMS fornece conteúdo, identidade e menus aos templates; cada tema controla a
estrutura HTML e os estilos das páginas públicas. O visual do painel
administrativo é independente dos temas.

O tema **Editorial** é uma segunda opção pronta para ativação em
`/admin/appearance`, com layout e paleta próprios para comparar com o tema
`default`.

## Menus e mídia no editor

Administradores gerenciam os menus em `/admin/appearance/menus`, escolhendo a
localização principal ou rodapé, adicionando páginas publicadas e links locais
ou HTTP(S), e mudando a ordem dos itens com os controles do painel. O tema
padrão usa `{{render_menu "primary"}}` e `{{render_menu "footer"}}`; páginas
removidas ou não publicadas são omitidas automaticamente.

Nos editores de posts e páginas, **Selecionar imagem destacada** e **Inserir
mídia** abrem a biblioteca de imagens em um modal HTMX. A imagem destacada é
pré-visualizada e validada contra a biblioteca ao salvar; a inserção inline
coloca Markdown de imagem no cursor atual.

---

## ⚡ Principais Destaques

- **Binário Único:** Instalação e execução instantâneas. Copiou, rodou, funcionou. Sem dependências externas de Node.js, Python ou Nginx/Apache.
- **SQLite Embarcado:** Zero configuração inicial de banco de dados. Tudo é armazenado de forma eficiente em um único arquivo local.
- **Arquitetura Híbrida:** Use como monólito tradicional (SSR com Go `html/template`) ou como Headless CMS puro consumindo a API REST nativa.
- **Fim da Cascata de CSS:** O core do CMS jamais injeta estilos pesados ou scripts no seu site. O frontend é 100% limpo e controlado pelo seu tema.
- **Ultra Leve:** Consumo mínimo de RAM (na casa de poucos megabytes) e inicialização em microssegundos.
