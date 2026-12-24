#!/bin/bash
# Backup do Files-SMB num arquivo .tar.gz guardado no servidor.
#
#   bash /opt/quasarfiles/backup.sh                                   configuração e usuários
#   bash /opt/quasarfiles/backup.sh --com-arquivos                    também os arquivos compartilhados
#   bash /opt/quasarfiles/backup.sh --com-arquivos --destino /mnt/x   em outra pasta (fora dos compartilhamentos)
#
# O arquivo tem senhas cifradas dos usuários: fica legível só pelo root. Nada é alterado nem apagado.
# Códigos de saída: 0 ok · 1 falha.
set -uo pipefail
HERE="$(cd "$(dirname "$0")" && pwd)"
. "$HERE/lib.sh" 2>/dev/null || . /opt/quasarfiles/lib.sh 2>/dev/null || { echo "::error:: lib.sh não encontrado"; exit 1; }
[[ $EUID -eq 0 ]] || { echo "::error:: rode como root"; exit 1; }
COM_ARQUIVOS=0; DESTINO="$PASTA_BACKUP"
while [[ $# -gt 0 ]]; do
  case "$1" in
    --com-arquivos) COM_ARQUIVOS=1; shift ;;
    --destino) DESTINO="${2:-}"; shift; [[ $# -gt 0 ]] && shift ;;
    -h|--help) sed -n '2,9p' "$0"; exit 0 ;;
    *) echo "::error:: opção desconhecida: $1"; exit 1 ;;
  esac
done
travar
init_log backup
fazer_backup "$COM_ARQUIVOS" "$DESTINO"
