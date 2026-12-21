#!/bin/bash
# Atualiza o QuasarFiles sem perder smb.conf, compartilhamentos, usuários nem configuração.
#
# Uso (como root):
#   bash atualizar.sh                                   # de dentro do pacote novo já extraído (Central NQ)
#   bash /opt/quasarfiles/atualizar.sh pacote.tar.gz    # a partir de um arquivo ou URL https://…
#   bash /opt/quasarfiles/atualizar.sh --reverter       # volta para a versão salva antes da última atualização
#
# Antes de trocar: confere o pacote e a saúde atual e salva a versão instalada. Depois: verifica tudo; se o
# painel não subir ou não ficar saudável, volta sozinho para a versão anterior (código 1).
# O Samba não é reiniciado: os usuários conectados não percebem a atualização.
# Códigos de saída: 0 ok · 1 falha (com volta feita) · 2 pacote/servidor incompatível (nada alterado) · 130/143.
set -uo pipefail

HERE="$(cd "$(dirname "$0")" && pwd)"
. "$HERE/lib.sh" 2>/dev/null || . /opt/quasarfiles/lib.sh 2>/dev/null || { echo "::error:: lib.sh não encontrado"; exit 1; }
[[ $EUID -eq 0 ]] || { echo "::error:: rode como root"; exit 1; }
trap '' HUP

ARG="${1:-}"
[[ "$ARG" == update || "$ARG" == atualizar ]] && ARG="" # a ação pode vir como $1

# ---------------- modo manual: --reverter ----------------
if [[ "$ARG" == --reverter ]]; then
  travar
  init_log atualizar-reverter "$@"
  ULT="$(ls -1dt "$BACKUPS"/arquivos-* 2>/dev/null | head -1)"
  [[ -n "$ULT" && -x "$ULT/bin/quasarfiles" ]] || { erro "nenhuma cópia de versão anterior em $BACKUPS"; exit 1; }
  echo "Voltar para $("$ULT/bin/quasarfiles" version 2>/dev/null | awk '{print $3}') (instalada agora: $("$APP/bin/quasarfiles" version 2>/dev/null | awk '{print $3}'))"
  if [[ -t 0 ]]; then
    read -rp "Confirmar? (s/N): " c
    [[ "$c" =~ ^[sS] ]] || { echo "cancelado"; exit 1; }
  fi
  titulo "Restaurando $ULT"
  restaurar_arquivos "$ULT"
  verificar_instalacao
  resumo
  exit $?
fi

# ---------------- modo "recebi um pacote": extrai e passa para o atualizar.sh da versão nova ----------------
if [[ -n "$ARG" ]]; then
  init_log atualizar-pacote "$@"
  TMP="$(mktemp -d /tmp/quasarfiles-pacote.XXXXXX)"
  trap 'rm -rf "$TMP"' EXIT
  titulo "Obtendo o pacote"
  if [[ "$ARG" =~ ^https:// ]]; then
    run_critico "download de $ARG" curl -fL --retry 3 -m 600 -o "$TMP/pacote.tar.gz" "$ARG"
  else
    [[ -f "$ARG" ]] || { erro "arquivo não encontrado: $ARG"; exit 2; }
    run_critico "pacote copiado" cp "$ARG" "$TMP/pacote.tar.gz"
  fi
  gzip -t "$TMP/pacote.tar.gz" 2>/dev/null && ok "pacote íntegro (gzip -t)" || { erro "pacote corrompido"; exit 2; }
  run_critico "pacote extraído" tar -xzf "$TMP/pacote.tar.gz" -C "$TMP"
  NEW="$(find "$TMP" -mindepth 2 -maxdepth 2 -name atualizar.sh | head -1)"
  [[ -n "$NEW" ]] && ok "atualizador da versão nova encontrado" || { erro "pacote inválido (sem atualizar.sh)"; exit 2; }
  trap - EXIT
  QF_PKG_TMP="$TMP" exec bash "$NEW"
fi
[[ -n "${QF_PKG_TMP:-}" && "$QF_PKG_TMP" == /tmp/quasarfiles-pacote.* ]] && trap 'rm -rf "$QF_PKG_TMP"' EXIT

# ---------------- atualização a partir do pacote extraído ----------------
PKG="$HERE"
travar
init_log atualizar
[[ "$PKG" != "$APP" ]] || { erro "informe o pacote novo: bash $APP/atualizar.sh <arquivo.tar.gz ou URL>"; exit 1; }
NOVA="$(tr -d '[:space:]' < "$PKG/VERSION" 2>/dev/null)"
ATUAL="$("$APP/bin/quasarfiles" version 2>/dev/null | awk '{print $3}')"
echo "${C_TIT}QuasarFiles — atualização de ${ATUAL:-?} para ${NOVA:-?}${C_0}"

titulo "Conferindo a instalação atual"
[[ -x "$APP/bin/quasarfiles" && -f "$ENVF" ]] && ok "QuasarFiles instalado em $APP" \
  || { erro "o QuasarFiles não está instalado neste servidor: use a ação Instalar"; exit 2; }
PORTA="$(http_port)"
saudavel "$PORTA" && ok "versão atual saudável" || aviso "a versão atual não está respondendo (a atualização segue; a verificação final dirá se resolveu)"
LIVRE=$(df -Pm "$APP" | awk 'NR==2 {print $4}')
(( LIVRE >= 200 )) && ok "espaço livre: ${LIVRE} MB" || { erro "pouco espaço em disco (${LIVRE} MB; mínimo 200 MB)"; exit 2; }

titulo "Conferindo o pacote novo"
confere_pacote "$PKG"
VBIN="$("$PKG/bin/quasarfiles" version 2>/dev/null | awk '{print $3}')"
[[ "$VBIN" == "$NOVA" ]] && ok "versão do binário confere com o arquivo VERSION" || aviso "binário diz $VBIN e VERSION diz $NOVA"
if [[ -n "$ATUAL" && "$ATUAL" != dev && "$ATUAL" != "$NOVA" ]] && [[ "$(printf '%s\n%s\n' "$ATUAL" "$NOVA" | sort -V | head -1)" == "$NOVA" ]]; then
  aviso "a versão nova ($NOVA) é MAIS ANTIGA que a instalada ($ATUAL)"
fi
if [[ -n "${NQ_PORT:-}" && "${NQ_PORT}" =~ ^[1-9][0-9]*$ && "$NQ_PORT" != "$PORTA" ]]; then
  aviso "a porta do cadastro na Central ($NQ_PORT) é diferente da porta em uso ($PORTA): mantida a $PORTA"
fi

# ---------------- cópia de segurança ----------------
titulo "Cópia de segurança"
install -d -m 0700 -o root -g root "$ROOTST" "$BACKUPS" || abortar "não consegui criar $BACKUPS"
ARQ="$BACKUPS/arquivos-${ATUAL:-anterior}-$(date +%Y%m%d-%H%M%S)"
salvar_arquivos "$ARQ" && ok "versão atual salva em $ARQ" || abortar "a cópia dos arquivos atuais falhou"
install -d -m 0750 "$SMB_BACKUPS" && cp -p "$SMBCONF" "$SMB_BACKUPS/smb.conf.antes-de-$NOVA" 2>/dev/null \
  && ok "smb.conf copiado ($SMB_BACKUPS/smb.conf.antes-de-$NOVA)" || aviso "não consegui copiar o smb.conf (ele não é alterado pela atualização)"
limpar_copias
info "mantidas as 3 últimas cópias dos arquivos"

reverter() {
  local rc="${1:-1}"
  trap - INT TERM
  titulo "Voltando para a versão anterior (${ATUAL:-?})"
  restaurar_arquivos "$ARQ"
  if saudavel "$PORTA"; then echo "Atualização desfeita: a versão ${ATUAL:-anterior} voltou a rodar."
  else erro "a versão anterior também não respondeu. Veja: journalctl -u quasarfiles -n 80"; fi
  echo "::error:: Atualização para $NOVA desfeita; a versão ${ATUAL:-anterior} continua instalada"
  exit "$rc"
}

titulo "Ajustes do Samba e do disco"
garantir_pacotes_novos
garantir_grupo_painel
garantir_smb3
checar_disco_dados

# ---------------- troca ----------------
titulo "Trocando os arquivos"
trap 'erro "atualização interrompida no meio da troca"; reverter 130' INT
trap 'erro "atualização cancelada (TERM) no meio da troca"; reverter 143' TERM
info "o Samba continua servindo os arquivos durante a troca"
run "painel parado" systemctl stop quasarfiles
install -m 0755 -o root -g root "$PKG/bin/quasarfiles" "$APP/bin/quasarfiles" && confere_sha "$PKG/bin/quasarfiles" "$APP/bin/quasarfiles" \
  && ok "binário novo instalado e conferido (sha256)" || { erro "falha ao instalar o binário"; reverter; }
install -m 0755 -o root -g root "$PKG/deploy/helper/qf-helper" "$APP/bin/qf-helper" && confere_sha "$PKG/deploy/helper/qf-helper" "$APP/bin/qf-helper" \
  && ok "helper novo instalado e conferido" || { erro "falha ao instalar o helper"; reverter; }
for s in instalar.sh atualizar.sh desinstalar.sh verificar.sh lib.sh; do
  install -m 0750 -o root -g root "$PKG/$s" "$APP/$s" || { erro "falha ao copiar $s"; reverter; }
done
install -m 0644 "$PKG/VERSION" "$APP/VERSION"
ok "scripts de manutenção atualizados"
install -m 0440 -o root -g root "$PKG/deploy/sudoers/quasarfiles" "$SUDOERS.novo" && visudo -cf "$SUDOERS.novo" >/dev/null 2>&1 \
  && mv "$SUDOERS.novo" "$SUDOERS" && ok "regra sudo atualizada e validada" || { rm -f "$SUDOERS.novo"; erro "regra sudo inválida"; reverter; }
install -m 0644 "$PKG/deploy/systemd/quasarfiles.service" "$UNIT" && systemctl daemon-reload \
  && ok "unidade systemd atualizada" || { erro "falha na unidade systemd"; reverter; }

titulo "Iniciando a versão nova"
R0="$(systemctl show -p NRestarts --value quasarfiles 2>/dev/null || echo 0)"
run "painel iniciado" systemctl start quasarfiles || reverter
subiu() {
  saudavel "$PORTA" && return 0
  local n; n="$(systemctl show -p NRestarts --value quasarfiles 2>/dev/null || echo 0)"
  if (( n - R0 >= 3 )); then erro "o painel novo caiu $((n - R0)) vezes seguidas ao subir"; return 2; fi
  return 1
}
OKSUBIU=0; rc=1
for ((i = 0; i < 90; i++)); do
  subiu; rc=$?
  [[ $rc -eq 0 ]] && { ok "versão nova respondendo (${i}s)"; OKSUBIU=1; break; }
  [[ $rc -eq 2 ]] && break
  sleep 1
done
if [[ $OKSUBIU -ne 1 ]]; then
  [[ $rc -ne 2 ]] && erro "a versão nova não respondeu em 90s"
  journalctl -u quasarfiles -n 15 --no-pager 2>/dev/null | sed 's/^/      /'
  reverter
fi
sleep 3
systemctl is-active --quiet quasarfiles && ok "painel continua ativo após a subida" || { erro "o painel caiu logo depois de subir"; reverter; }
trap - INT TERM # versão nova no ar: daqui em diante só verificação

verificar_instalacao "$NOVA"
if resumo; then
  echo; echo "${C_OK}QuasarFiles atualizado para $NOVA e verificado.${C_0}"
  exit 0
fi
echo "::error:: A versão $NOVA está no ar, mas a verificação apontou erros (acima). Rode: bash $APP/verificar.sh"
exit 1
