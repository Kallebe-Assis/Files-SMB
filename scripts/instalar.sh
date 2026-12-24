#!/bin/bash
# Instalador do Files-SMB (painel do Samba) para Debian 12 — contêiner LXC ou VM.
#
# Uso (como root, dentro da pasta do pacote extraído):
#   bash instalar.sh                # painel na porta 8445
#   bash instalar.sh --porta 9000   # painel em outra porta
#   bash scripts/instalar.sh        # de um clone do repositório (Painel Origem): baixa o pacote pronto da Release
#
# Pela Central NQ: roda sem perguntas; a porta vem de NQ_PORT (cadastro) quando não há --porta.
# Pode rodar de novo sem perder nada: mantém smb.conf, compartilhamentos, usuários, administrador e configuração.
# Se a reinstalação falhar depois de trocar o programa, volta sozinha para a versão que estava instalada.
# Códigos de saída: 0 ok · 1 falha · 2 servidor incompatível (nada alterado) · 130/143 interrompido.
set -uo pipefail

PKG="$(cd "$(dirname "$0")" && pwd)"
. "$PKG/lib.sh" || { echo "::error:: lib.sh não encontrado em $PKG"; exit 1; }

ARGS=("$@")
PORTA=""
while [[ $# -gt 0 ]]; do
  case "$1" in
    --porta) PORTA="${2:-}"; shift 2 ;;
    -h|--help) sed -n '2,13p' "$0"; exit 0 ;;
    install|instalar) shift ;; # a ação pode vir como $1 (mesmo script para várias ações)
    *) echo "::error:: opção desconhecida: $1"; exit 1 ;;
  esac
done

[[ $EUID -eq 0 ]] || { echo "::error:: rode como root (use: su -)"; exit 1; }

# ---------------- clone do repositório: baixa o pacote pronto e continua pelo instalador dele ----------------
if do_repositorio "$PKG"; then
  init_log instalar-repositorio "$@"
  titulo "Obtendo o pacote"
  ler_env_repositorio "$PKG/../.env"
  achar_pacote "$PKG/.." || exit 1
  baixar_pacote "$PACOTE_URL" instalar.sh
  trap - EXIT
  QF_PKG_TMP="$PKG_TMP" exec bash "$PKG_SCRIPT" "${ARGS[@]}"
fi
trap apagar_pacote_tmp EXIT

travar
init_log instalar "$@"
trap '' HUP # queda do SSH numa execução manual não interrompe

# reinstalação mantém a porta configurada; 1ª instalação usa a do cadastro da Central (NQ_PORT)
[[ -z "$PORTA" && -f "$ENVF" ]] && PORTA="$(http_port)"
[[ -z "$PORTA" && "${NQ_PORT:-0}" =~ ^[1-9][0-9]*$ ]] && PORTA="$NQ_PORT"
[[ -z "$PORTA" && "${QF_HTTP_ADDR:-}" =~ :([0-9]+)$ ]] && PORTA="${BASH_REMATCH[1]}"
PORTA="${PORTA:-$PORTA_PADRAO}"
[[ "$PORTA" =~ ^[0-9]+$ ]] && (( PORTA >= 1 && PORTA <= 65535 )) || incompativel "porta inválida: $PORTA"
(( PORTA != 445 && PORTA != 139 )) || incompativel "a porta $PORTA é do próprio Samba: cadastre outra porta para o painel"

VERSAO="$(tr -d '[:space:]' < "$PKG/VERSION" 2>/dev/null)"
echo "${C_TIT}Files-SMB ${VERSAO} — instalação${C_0}"
REINSTALL=0
[[ -x "$APP/bin/quasarfiles" && -f "$ENVF" ]] && REINSTALL=1
[[ $REINSTALL -eq 1 ]] && info "instalação anterior encontrada: será reinstalado mantendo dados e configurações"
if [[ -n "${NQ_DIR:-}" && "${NQ_DIR%/}" != "$APP" ]]; then
  aviso "a pasta do cadastro na Central (${NQ_DIR}) é ignorada: o Files-SMB sempre instala em $APP"
fi

# ---------------- 1. pré-checagem (nada é alterado; incompatível → código 2) ----------------
precheck_sistema
titulo "Conferindo o pacote e as portas"
confere_pacote "$PKG"
precheck_porta "$PORTA" "painel web" quasarfiles
precheck_porta 445 "Samba (SMB)" smbd
checar_disco_dados

# ---------------- 2. pacotes ----------------
titulo "Pacotes do sistema"
PACOTES=(samba smbclient sudo curl ca-certificates iproute2 procps util-linux)
FALTAM=()
for p in "${PACOTES[@]}"; do dpkg -s "$p" 2>/dev/null | grep -q "^Status: install ok installed" || FALTAM+=("$p"); done
if (( ${#FALTAM[@]} == 0 )); then
  ok "todos os pacotes já estão instalados"
else
  info "faltam: ${FALTAM[*]}"
  precheck_apt
  run "lista de pacotes atualizada (apt-get update)" apt-get update -q \
    || abortar "o apt não alcança o repositório (sem internet?). Instale antes, por espelho/proxy do apt: ${FALTAM[*]}"
  run_critico "pacotes instalados (${FALTAM[*]})" apt-get install -y -q -o Dpkg::Options::=--force-confold "${FALTAM[@]}"
fi
for p in "${PACOTES[@]}"; do dpkg -s "$p" >/dev/null 2>&1 || abortar "o pacote $p não ficou instalado"; done
ok "pacotes conferidos no dpkg"

# ---------------- 3. usuário, grupo e pastas ----------------
titulo "Usuário e pastas"
getent group sambashare >/dev/null && ok "grupo sambashare já existe" || run_critico "grupo sambashare criado" groupadd --system sambashare
if id quasarfiles >/dev/null 2>&1; then ok "usuário quasarfiles já existe"
else run_critico "usuário de sistema quasarfiles criado (sem login)" useradd --system --home-dir "$DATA" --shell /usr/sbin/nologin quasarfiles; fi
garantir_grupo_painel
run_critico "pastas do programa" install -d -m 0755 -o root -g root "$APP" "$APP/bin"
run_critico "pasta de dados" install -d -m 0750 -o quasarfiles -g quasarfiles "$DATA"
run_critico "área de preparo do smb.conf" install -d -m 0700 -o quasarfiles -g quasarfiles "$DATA/staging"
run_critico "pasta do root (cópias das versões)" install -d -m 0700 -o root -g root "$ROOTST" "$BACKUPS"
run_critico "pasta de configuração" install -d -m 0750 -o root -g quasarfiles "$ETC"
run_critico "pasta de backups do smb.conf" install -d -m 0750 -o root -g root "$SMB_BACKUPS"

# ---------------- 4. Samba ----------------
titulo "Preparando o Samba"
[[ -f "$SMBCONF" ]] || abortar "o pacote samba não criou $SMBCONF"
if [[ ! -f "$SMB_BACKUPS/smb.conf.original" ]]; then
  run "cópia do smb.conf original ($SMB_BACKUPS/smb.conf.original)" cp -p "$SMBCONF" "$SMB_BACKUPS/smb.conf.original"
else
  ok "cópia do smb.conf original já existe"
fi
# SMB3 como mínimo quando o smb.conf não define outro protocolo mínimo
garantir_smb3
run "smbd habilitado no boot" systemctl enable smbd
if systemctl is-active --quiet smbd; then ok "smbd já está rodando"
else run_critico "smbd iniciado" systemctl start smbd; fi

# ---------------- 5. arquivos do programa ----------------
titulo "Instalando o Files-SMB $VERSAO"
ARQ=""
if [[ $REINSTALL -eq 1 ]]; then
  ATUAL="$("$APP/bin/quasarfiles" version 2>/dev/null | awk '{print $3}')"
  ARQ="$BACKUPS/arquivos-${ATUAL:-anterior}-$(date +%Y%m%d-%H%M%S)"
  salvar_arquivos "$ARQ" && ok "versão instalada (${ATUAL:-?}) salva em $ARQ" || abortar "não consegui salvar a versão instalada"
  limpar_copias
fi

voltar() {
  trap - INT TERM
  if [[ -n "$ARQ" ]]; then
    titulo "Voltando para a versão que estava instalada"
    restaurar_arquivos "$ARQ"
  fi
  echo "${C_ERR}A instalação não terminou.${C_0} Log: $QF_LOG"
  exit "${1:-1}"
}
trap 'erro "instalação interrompida"; voltar 130' INT
trap 'erro "instalação cancelada (TERM)"; voltar 143' TERM

if systemctl is-active --quiet quasarfiles; then run "serviço anterior parado para a troca" systemctl stop quasarfiles; fi
install -m 0755 -o root -g root "$PKG/bin/quasarfiles" "$APP/bin/quasarfiles" && confere_sha "$PKG/bin/quasarfiles" "$APP/bin/quasarfiles" \
  && ok "binário instalado e conferido (sha256)" || { erro "falha ao instalar o binário"; voltar; }
install -m 0755 -o root -g root "$PKG/deploy/helper/qf-helper" "$APP/bin/qf-helper" && confere_sha "$PKG/deploy/helper/qf-helper" "$APP/bin/qf-helper" \
  && ok "helper de sistema instalado e conferido" || { erro "falha ao instalar o helper"; voltar; }
for s in instalar.sh atualizar.sh desinstalar.sh verificar.sh backup.sh lib.sh; do
  install -m 0750 -o root -g root "$PKG/$s" "$APP/$s" || { erro "falha ao copiar $s"; voltar; }
done
install -m 0644 "$PKG/VERSION" "$APP/VERSION"
ok "scripts de manutenção copiados para $APP"
ln -sf "$APP/bin/quasarfiles" /usr/local/bin/quasarfiles && ok "atalho /usr/local/bin/quasarfiles"
install -m 0440 -o root -g root "$PKG/deploy/sudoers/quasarfiles" "$SUDOERS.novo" && visudo -cf "$SUDOERS.novo" >/dev/null 2>&1 \
  && mv "$SUDOERS.novo" "$SUDOERS" && ok "regra sudo instalada e validada (visudo)" || { rm -f "$SUDOERS.novo"; erro "regra sudo inválida"; voltar; }

# ---------------- 6. configuração ----------------
titulo "Gravando a configuração"
if [[ ! -f "$ENVF" ]]; then
  cat > "$ENVF" <<'EOF'
# Configuração do Files-SMB. Depois de editar: systemctl restart quasarfiles
# Endereço do painel (prefira o IP da LAN/VLAN de gestão, ex.: 10.0.0.5:8445)
QF_HTTP_ADDR=:8445
# Pastas onde compartilhamentos podem ser criados (separadas por espaço)
QF_ALLOWED_ROOTS="/mnt /srv /data"
# HTTPS (recomendado): caminhos do certificado e da chave; vazio = HTTP
QF_TLS_CERT=
QF_TLS_KEY=
EOF
  ok "arquivo de configuração criado"
  # 1ª instalação: aproveita o que veio no ambiente (ver .env.example)
  for v in QF_DOMAIN_ADDR QF_ALLOWED_ROOTS QF_TLS_CERT QF_TLS_KEY; do
    [[ -n "${!v:-}" ]] || continue
    if valor_seguro "${!v}"; then env_put "$v" "\"${!v}\""; ok "$v definido pelo ambiente"
    else aviso "$v ignorado: o valor tem aspas, \$ ou barra invertida"; fi
  done
else
  ok "mantendo a configuração existente"
fi
ENDERECO=":$PORTA"
if [[ -f "$ENVF" && "$(env_get QF_HTTP_ADDR)" == *":$PORTA" ]]; then ENDERECO="$(env_get QF_HTTP_ADDR)"; fi # mantém o IP escolhido
re_endereco="^[][0-9a-zA-Z.:-]*:$PORTA\$"
if [[ $REINSTALL -eq 0 && "${QF_HTTP_ADDR:-}" =~ $re_endereco ]]; then ENDERECO="$QF_HTTP_ADDR"; fi
env_put QF_HTTP_ADDR "$ENDERECO"
env_put QF_DATA_DIR "$DATA"
env_put QF_SMB_CONF "$SMBCONF"
env_put QF_HELPER "$APP/bin/qf-helper"
grep -q '^QF_ALLOWED_ROOTS=' "$ENVF" || env_put QF_ALLOWED_ROOTS '"/mnt /srv /data"'
gravar_central
chown root:quasarfiles "$ENVF" && chmod 0640 "$ENVF"
[[ "$(stat -c '%U:%G:%a' "$ENVF")" == root:quasarfiles:640 ]] && ok "$ENVF gravado (porta $PORTA)" || { erro "permissões de $ENVF não ficaram certas"; voltar; }

# ---------------- 7. serviço ----------------
titulo "Ativando o painel"
install -m 0644 "$PKG/deploy/systemd/quasarfiles.service" "$UNIT" && systemctl daemon-reload \
  && ok "unidade systemd instalada" || { erro "falha na unidade systemd"; voltar; }
run "quasarfiles habilitado no boot" systemctl enable quasarfiles
run "quasarfiles iniciado" systemctl restart quasarfiles || voltar
if ! esperar "painel respondendo em http://127.0.0.1:$PORTA" 60 saudavel "$PORTA"; then
  journalctl -u quasarfiles -n 15 --no-pager 2>/dev/null | sed 's/^/      /'
  erro "o painel não respondeu; veja: journalctl -u quasarfiles -n 80"
  voltar
fi
trap - INT TERM

# ---------------- 8. verificação final ----------------
verificar_instalacao "$(awk '{print $1}' "$PKG/VERSION" 2>/dev/null | tr -d '[:space:]')"

IP="$(hostname -I 2>/dev/null | awk '{print $1}')"
if resumo; then
  echo
  echo "${C_OK}Files-SMB $VERSAO instalado e verificado.${C_0}"
  echo "  Painel:     http://$IP:$PORTA   (no primeiro acesso você cria o administrador)"
  echo "  Rede:       \\\\$IP\\<compartilhamento>  (porta 445)"
  echo "  Verificar:  bash $APP/verificar.sh"
  [[ $CENTRAL -eq 1 ]] && echo "::ok:: Files-SMB $VERSAO instalado: http://$IP:$PORTA"
  exit 0
fi
echo
echo "::error:: A instalação terminou com erros na verificação. Corrija os itens acima e rode de novo (os dados são mantidos)."
exit 1
