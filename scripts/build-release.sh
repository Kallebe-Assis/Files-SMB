#!/bin/bash
# Gera o pacote de instalação do Files-SMB (na máquina de desenvolvimento — Git Bash no Windows serve — ou no
# GitHub Actions, workflow «Pacote»).
#
#   bash scripts/build-release.sh
#   -> release/quasarfiles-<versão>-linux-amd64.tar.gz
#
# O pacote leva o binário pronto (templates, CSS e htmx embutidos): o servidor não precisa de Go nem do código.
set -euo pipefail
cd "$(dirname "$0")/.."

# VERSION guarda MAIOR.MENOR (ex.: 0.1); o último número é a quantidade de commits, então cada commit publicado
# é uma versão maior que a anterior (0.1.7, 0.1.8, ...). Com 3 números no arquivo, vale ele.
BASE="$(tr -d '[:space:]' < VERSION)"
if [[ "$BASE" =~ ^[0-9]+\.[0-9]+$ ]]; then
  N="$(git rev-list --count HEAD 2>/dev/null || echo 0)"
  VERSION="$BASE.$N"
else
  VERSION="$BASE"
fi
COMMIT="$(git rev-parse --short HEAD 2>/dev/null || echo dev)"
DATE="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
NAME="quasarfiles-$VERSION-linux-amd64"
OUT="release/$NAME"
MOD=github.com/Kallebe-Assis/Files-SMB

[[ -s internal/web/static/htmx.min.js ]] || { echo "falta internal/web/static/htmx.min.js (htmx 2.0.4 versionado no repositório)"; exit 1; }

echo "==> Testes"
go vet ./...
go test ./...

echo "==> Binário linux/amd64 $VERSION ($COMMIT)"
rm -rf "$OUT"; mkdir -p "$OUT/bin"
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath \
  -ldflags "-s -w -X $MOD/internal/buildinfo.Version=$VERSION -X $MOD/internal/buildinfo.Commit=$COMMIT -X $MOD/internal/buildinfo.BuildDate=$DATE" \
  -o "$OUT/bin/quasarfiles" ./cmd/quasarfiles

echo "==> Montando o pacote"
cp -r deploy "$OUT/deploy"
cp scripts/instalar.sh scripts/atualizar.sh scripts/desinstalar.sh scripts/verificar.sh scripts/backup.sh scripts/lib.sh README.md "$OUT/"
echo "$VERSION" > "$OUT/VERSION"
# finais de linha Unix nos scripts e arquivos de sistema (o Windows pode ter convertido)
find "$OUT" -type f \( -name '*.sh' -o -path '*/deploy/*' \) -exec sed -i 's/\r$//' {} +
chmod 0755 "$OUT/bin/quasarfiles" "$OUT/deploy/helper/qf-helper" "$OUT"/*.sh
for s in "$OUT"/*.sh "$OUT/deploy/helper/qf-helper"; do bash -n "$s"; done
( cd release && tar --owner=0 --group=0 -czf "$NAME.tar.gz" "$NAME" )
rm -rf "$OUT"
echo "Pronto: release/$NAME.tar.gz"
