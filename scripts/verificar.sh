#!/bin/bash
# Confere a instalação do QuasarFiles e do Samba sem alterar nada.
#   bash /opt/quasarfiles/verificar.sh
# Código de saída: 0 tudo certo · 1 há erros.
set -uo pipefail
HERE="$(cd "$(dirname "$0")" && pwd)"
. "$HERE/lib.sh" 2>/dev/null || . /opt/quasarfiles/lib.sh 2>/dev/null || { echo "::error:: lib.sh não encontrado"; exit 1; }
[[ $EUID -eq 0 ]] || { echo "::error:: rode como root"; exit 1; }
init_log verificar "$@"
echo "${C_TIT}QuasarFiles $(cat "$APP/VERSION" 2>/dev/null || echo '?') — verificação${C_0}"
verificar_instalacao
resumo
