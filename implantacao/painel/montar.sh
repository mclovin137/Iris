#!/usr/bin/env bash
# Monta o painel como arquivos estáticos para a Cloudflare. Uso: montar.sh https://endereco-da-iris
set -euo pipefail
cd "$(dirname "$0")/../.."
url=${1:?informe o endereço https da Íris}
[[ "$url" =~ ^https://[A-Za-z0-9.-]+(:[0-9]+)?$ ]] || { echo "endereço inválido: use https://host, sem barra no fim" >&2; exit 1; }
saida=implantacao/painel/publico
rm -rf "$saida"
mkdir -p "$saida/design"
cp painel/painel.js painel/painel.css "$saida/"
cp design/*.css "$saida/design/"
sed 's|<script src="painel.js" defer></script>|<script src="config.js"></script>\n  &|' painel/index.html > "$saida/index.html"
grep -q config.js "$saida/index.html"
printf 'window.IRIS_URL = "%s";\n' "$url" > "$saida/config.js"
cat > "$saida/_headers" <<FIM
/*
  Content-Security-Policy: default-src 'none'; script-src 'self'; style-src 'self'; connect-src $url; form-action 'none'; frame-ancestors 'none'; base-uri 'none'
  X-Content-Type-Options: nosniff
  Referrer-Policy: no-referrer
FIM
echo "pronto em $saida"
