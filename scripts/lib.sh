#!/bin/bash
# lib.sh — funções comuns dos scripts do Files-SMB (instalar, atualizar, desinstalar, verificar).
#
# Segue o contrato da Central NQ (Samba Linux/01-contrato-central.md):
#   - sem terminal ou com NQ_ACTION definido, imprime os marcadores ::step:: ::ok:: ::info:: ::error::
#   - nunca pergunta nada sem terminal; trava contra duas execuções (flock); log em /var/log/quasarfiles
#   - códigos de saída: 0 ok · 1 falha (com volta feita) · 2 incompatível, nada alterado · 130/143 interrompido

APP=/opt/quasarfiles
DATA=/var/lib/quasarfiles
ROOTST=/var/lib/quasarfiles-root   # só o root altera: cópias de segurança das versões
BACKUPS=$ROOTST/backups
ETC=/etc/quasarfiles
ENVF=$ETC/quasarfiles.env
UNIT=/etc/systemd/system/quasarfiles.service
SUDOERS=/etc/sudoers.d/quasarfiles
LOGDIR=/var/log/quasarfiles
LOCKF=/run/lock/quasarfiles.lock
SMBCONF=/etc/samba/smb.conf
SMB_BACKUPS=/etc/samba/backups
PORTA_PADRAO=8445
# arquivos do programa que entram na cópia de segurança e na volta automática
ARQS=(bin/quasarfiles bin/qf-helper instalar.sh atualizar.sh desinstalar.sh verificar.sh backup.sh lib.sh VERSION)

OKS=0; WARNS=0; FAILS=0
WARN_LIST=(); FAIL_LIST=()
QF_LOG=/dev/null

# Modo Central: a saída vai para o painel da Central (sem cores, com marcadores).
if [[ -n "${NQ_ACTION:-}" || ! -t 1 ]]; then CENTRAL=1; else CENTRAL=0; fi
# Saída sóbria: sem cores nem símbolos, só rótulos em texto.
C_OK=""; C_WARN=""; C_ERR=""; C_TIT=""; C_DIM=""; C_0=""
export NO_COLOR=1 TERM="${TERM:-dumb}" DEBIAN_FRONTEND=noninteractive

# ---------------- registro e saída ----------------

init_log() {
  mkdir -p "$LOGDIR" 2>/dev/null && chmod 750 "$LOGDIR" 2>/dev/null
  QF_LOG="$LOGDIR/$1-$(date +%Y%m%d-%H%M%S).log"
  : > "$QF_LOG" 2>/dev/null || QF_LOG=/dev/null
  log "===== $1 iniciado por $(id -un) em $(hostname) — $(date -R)"
  log "argumentos: ${*:2}"
  [[ -n "${NQ_ACTION:-}" ]] && log "pela Central NQ: ação=$NQ_ACTION versão=${NQ_PROJECT_VERSION:-?} servidor=${NQ_SERVER_NAME:-?}"
  ls -1t "$LOGDIR"/*.log 2>/dev/null | tail -n +41 | xargs -r rm -f
}
log() { echo "[$(date '+%F %T')] $*" >> "$QF_LOG"; }

titulo() {
  SECAO="$*"
  if [[ $CENTRAL -eq 1 ]]; then echo "::step:: $*"; else echo; echo "== $*"; fi
  log "==> $*"
}
info() {
  if [[ $CENTRAL -eq 1 ]]; then echo "::info:: $*"; else echo "          $*"; fi
  log "INFO: $*"
}
# Durante a verificação final (VERIF=1), cada item também vira uma linha ::check:: da aba Verificação da Central:
#   ::check:: ok|warn|fail|<nome>|<detalhe>   (nome = seção atual; detalhe = a frase, sem "|")
VERIF=0; SECAO=""
check_linha() { [[ $CENTRAL -eq 1 && $VERIF -eq 1 ]] && echo "::check:: $1|${SECAO//|//}|${2//|//}"; return 0; }
ok() {
  OKS=$((OKS + 1))
  if [[ $CENTRAL -eq 1 ]]; then echo "::ok:: $*"; else echo "  [ ok ]  $*"; fi
  check_linha ok "$*"
  log "OK: $*"
}
aviso() {
  WARNS=$((WARNS + 1)); WARN_LIST+=("$*")
  echo "  [aviso] $*"
  check_linha warn "$*"
  log "AVISO: $*"
}
erro() {
  FAILS=$((FAILS + 1)); FAIL_LIST+=("$*")
  if [[ $CENTRAL -eq 1 ]]; then echo "::error:: $*"; else echo "  [erro]  $*"; fi
  check_linha fail "$*"
  log "ERRO: $*"
}

resumo() {
  echo
  if [[ $CENTRAL -eq 0 ]]; then echo "== Resumo"; fi
  echo "  ${C_OK}${OKS} verificação(ões) ok${C_0}, ${C_WARN}${WARNS} aviso(s)${C_0}, ${C_ERR}${FAILS} erro(s)${C_0}"
  local x
  for x in "${WARN_LIST[@]}"; do echo "  [aviso] $x"; done
  if [[ $CENTRAL -eq 0 ]]; then for x in "${FAIL_LIST[@]}"; do echo "  [erro]  $x"; done; fi
  [[ "$QF_LOG" != /dev/null ]] && echo "  Log completo no servidor: $QF_LOG"
  log "RESUMO: ok=$OKS avisos=$WARNS erros=$FAILS"
  [[ $FAILS -eq 0 ]]
}

# incompativel: servidor não atende; NADA foi alterado (código 2 do contrato)
incompativel() {
  erro "$*"
  echo "Servidor incompatível: nada foi alterado."
  log "INCOMPATÍVEL: $*"
  exit 2
}

# abortar: falha depois de começar a alterar (código 1)
abortar() {
  erro "$*"
  echo "${C_ERR}Processo interrompido.${C_0} Veja os itens acima; o log completo está em $QF_LOG"
  exit 1
}

# run "descrição" comando args...   — roda, registra a saída e confere o código de saída
run() {
  local desc="$1"; shift
  log "\$ $*"
  local out rc
  out="$("$@" 2>&1)"; rc=$?
  [[ -n "$out" ]] && printf '%s\n' "$out" >> "$QF_LOG"
  if [[ $rc -eq 0 ]]; then
    ok "$desc"
  else
    erro "$desc (código de saída $rc)"
    printf '%s\n' "$out" | tail -n 6 | sed 's/^/      /'
  fi
  return $rc
}
run_critico() { run "$@" || abortar "etapa obrigatória falhou: $1"; }

# esperar "descrição" segundos comando args...   — repete até dar certo ou o tempo acabar
esperar() {
  local desc="$1" max="$2"; shift 2
  local i
  for ((i = 0; i < max; i++)); do
    if "$@" >/dev/null 2>&1; then ok "$desc (${i}s)"; return 0; fi
    sleep 1
  done
  erro "$desc: não aconteceu em ${max}s"
  return 1
}

checa() {
  local desc="$1"; shift
  if "$@" >/dev/null 2>&1; then ok "$desc"; return 0; fi
  erro "$desc"; return 1
}

confere_sha() { [[ -f "$1" && -f "$2" ]] && [[ "$(sha256sum < "$1")" == "$(sha256sum < "$2")" ]]; }

# trava: uma operação do Files-SMB por vez neste servidor
travar() {
  mkdir -p "$(dirname "$LOCKF")"
  exec 9>"$LOCKF"
  if ! flock -n 9; then
    erro "outra instalação/atualização/remoção do Files-SMB está rodando neste servidor. Aguarde ela terminar"
    exit 1
  fi
}

# ---------------- configuração (quasarfiles.env) ----------------

env_get() { grep -E "^$1=" "$ENVF" 2>/dev/null | head -1 | cut -d= -f2- | sed -E 's/^"(.*)"$/\1/'; }
http_port() { local a; a="$(env_get QF_HTTP_ADDR)"; a="${a##*:}"; echo "${a:-$PORTA_PADRAO}"; }

# env_put CHAVE VALOR: troca (ou acrescenta) CHAVE=VALOR em $ENVF
env_put() {
  local tmp="$ENVF.tmp.$$"
  awk -v k="$1" -v v="$2" 'BEGIN{d=0} index($0, k"=")==1 {print k"="v; d=1; next} {print} END{if(!d) print k"="v}' "$ENVF" > "$tmp" \
    && cat "$tmp" > "$ENVF" && rm -f "$tmp"
}

porta_dono() {
  local flag=-ltnpH; [[ "${2:-tcp}" == udp ]] && flag=-lunpH
  ss $flag "sport = :$1" 2>/dev/null | grep -o 'users:(("[^"]*"' | head -1 | cut -d'"' -f2
}

saudavel() { curl -fsS -m 3 "http://127.0.0.1:$1/api/v1/health" 2>/dev/null | grep -q '"ok":true'; }

# ---------------- proteção ao apagar ----------------

# apagar_pasta CAMINHO: recusa caminhos de sistema mesmo se uma variável vier errada
apagar_pasta() {
  local p="${1%/}"
  case "$p" in
    ""|/|/bin|/boot|/dev|/etc|/home|/lib|/lib64|/mnt|/media|/opt|/proc|/root|/run|/sbin|/srv|/sys|/tmp|/usr|/usr/*bin|/usr/lib|/var|/var/lib|/var/log|/var/lib/docker|/etc/samba|/data)
      erro "recusei apagar $p (pasta protegida)"; return 1 ;;
  esac
  [[ "$p" == /opt/quasarfiles || "$p" == /var/lib/quasarfiles* || "$p" == /etc/quasarfiles ]] \
    || { erro "recusei apagar $p (fora das pastas do Files-SMB)"; return 1; }
  [[ -e "$p" ]] || return 0
  run "pasta $p apagada" rm -rf -- "$p"
}

# ---------------- pré-checagem ----------------

# precheck_sistema: só lê; qualquer falta sai com 2 (nada alterado)
precheck_sistema() {
  titulo "Verificando o servidor"
  [[ $EUID -eq 0 ]] && ok "executando como root" || { erro "rode como root (use: su -)"; exit 1; }

  if [[ -r /etc/os-release ]]; then
    . /etc/os-release
    if [[ "${ID:-}" == debian && "${VERSION_ID:-}" == 12 ]]; then ok "sistema: ${PRETTY_NAME}"
    elif [[ "${ID:-}" == debian || "${ID_LIKE:-}" == *debian* ]]; then aviso "sistema ${PRETTY_NAME:-?}: testado só no Debian 12"
    else incompativel "sistema ${PRETTY_NAME:-desconhecido} não suportado: use Debian 12"; fi
  else
    incompativel "não encontrei /etc/os-release (use Debian 12)"
  fi
  command -v apt-get >/dev/null || incompativel "apt-get não encontrado (use Debian 12)"
  [[ "$(ps -p 1 -o comm= 2>/dev/null)" == systemd ]] && ok "systemd é o init" || incompativel "o systemd não é o init deste sistema"
  [[ "$(uname -m)" == x86_64 ]] && ok "arquitetura x86_64" || incompativel "arquitetura $(uname -m) não suportada (o pacote é amd64)"

  local virt tipo
  virt="$(systemd-detect-virt 2>/dev/null || echo none)"
  case "$virt" in
    lxc|lxc-libvirt) tipo=lxc ;;
    none) tipo=physical ;;
    kvm|qemu|vmware|microsoft|oracle|xen|bochs|parallels|bhyve|hyperv) tipo=vm ;;
    *) tipo=other ;;
  esac
  ok "ambiente: $virt ($tipo)"
  if [[ -n "${NQ_HOST_TYPE:-}" && "$NQ_HOST_TYPE" != "$tipo" ]]; then
    aviso "o cadastro na Central diz «$NQ_HOST_TYPE», mas este servidor parece «$tipo»: confira o tipo do servidor na Central"
  fi
  if [[ -r /proc/self/uid_map ]] && ! grep -qE '^\s*0\s+0\s' /proc/self/uid_map; then
    info "LXC não privilegiado: as pastas do bind mount precisam do grupo sambashare mapeado (GID + 100000 no host)"
  fi

  local ram_mb disk_mb
  ram_mb=$(( $(awk '/MemTotal/ {print $2}' /proc/meminfo) / 1024 ))
  if (( ram_mb >= 900 )); then ok "memória: ${ram_mb} MB"
  elif (( ram_mb >= 450 )); then aviso "memória: ${ram_mb} MB (recomendado 2048 MB)"
  else incompativel "memória insuficiente: ${ram_mb} MB (mínimo 512 MB)"; fi
  disk_mb=$(df -Pm / | awk 'NR==2 {print $4}')
  if (( disk_mb >= 2000 )); then ok "disco livre: $((disk_mb / 1024)) GB"
  elif (( disk_mb >= 500 )); then aviso "disco livre: ${disk_mb} MB (recomendado 2 GB)"
  else incompativel "disco livre insuficiente: ${disk_mb} MB (mínimo 500 MB)"; fi
  if [[ "$(timedatectl show -p NTPSynchronized --value 2>/dev/null)" == yes ]]; then ok "relógio sincronizado (NTP)"
  else aviso "relógio sem NTP confirmado (no LXC vale o relógio do Proxmox)"; fi
}

# precheck_porta PORTA "uso" donos-aceitos...
precheck_porta() {
  local porta="$1" uso="$2"; shift 2
  local dono; dono="$(porta_dono "$porta" tcp)"
  if [[ -z "$dono" ]]; then ok "porta $porta/tcp livre ($uso)"; return 0; fi
  local a; for a in "$@"; do [[ "$dono" == "$a" ]] && { ok "porta $porta/tcp já é do $dono ($uso)"; return 0; }; done
  incompativel "porta $porta/tcp ocupada por '$dono' ($uso). Libere a porta ou cadastre outra porta na Central"
}

precheck_apt() {
  if getent hosts deb.debian.org >/dev/null 2>&1; then ok "DNS resolve deb.debian.org"
  else aviso "não resolvo deb.debian.org (sem internet?): o apt só funciona com proxy ou espelho local"; fi
  if pgrep -x 'apt-get|apt|dpkg|unattended-upgr' >/dev/null 2>&1; then
    info "outro processo do apt está rodando; aguardando até 3 min"
    local i; for i in $(seq 1 180); do pgrep -x 'apt-get|apt|dpkg|unattended-upgr' >/dev/null 2>&1 || break; sleep 1; done
    pgrep -x 'apt-get|apt|dpkg|unattended-upgr' >/dev/null 2>&1 && abortar "o apt continua ocupado por outro processo; tente de novo em alguns minutos"
  fi
  ok "apt livre"
}

# confere_pacote PASTA: o pacote tem tudo e o binário roda aqui
confere_pacote() {
  local pkg="$1" f
  for f in bin/quasarfiles deploy/helper/qf-helper deploy/sudoers/quasarfiles deploy/systemd/quasarfiles.service \
           instalar.sh atualizar.sh desinstalar.sh verificar.sh backup.sh lib.sh VERSION; do
    [[ -s "$pkg/$f" ]] || incompativel "pacote incompleto: falta $f (use o pacote gerado pelo scripts/build-release.sh / Release build-<commit>)"
  done
  ok "pacote completo"
  chmod 0755 "$pkg/bin/quasarfiles" "$pkg/deploy/helper/qf-helper" 2>/dev/null
  local v; v="$("$pkg/bin/quasarfiles" version 2>/dev/null | awk '{print $3}')"
  [[ -n "$v" ]] && ok "binário do pacote roda nesta máquina (versão $v)" || incompativel "o binário do pacote não roda nesta máquina"
  bash -n "$pkg/deploy/helper/qf-helper" && ok "helper sem erro de sintaxe" || incompativel "helper do pacote com erro de sintaxe"
}

# ---------------- cópia e volta ----------------

# salvar_arquivos DESTINO: guarda a versão instalada (programa, unidade, sudoers, configuração)
salvar_arquivos() {
  local dst="$1" f
  install -d -m 0700 -o root -g root "$dst" || return 1
  for f in "${ARQS[@]}"; do
    [[ -e "$APP/$f" ]] && { mkdir -p "$dst/$(dirname "$f")"; cp -a "$APP/$f" "$dst/$f"; }
  done
  [[ -f "$UNIT" ]] && cp -a "$UNIT" "$dst/quasarfiles.service"
  [[ -f "$SUDOERS" ]] && cp -a "$SUDOERS" "$dst/sudoers"
  [[ -f "$ENVF" ]] && cp -a "$ENVF" "$dst/quasarfiles.env"
  [[ ! -e "$APP/bin/quasarfiles" ]] || confere_sha "$APP/bin/quasarfiles" "$dst/bin/quasarfiles"
}

# restaurar_arquivos ORIGEM: volta a versão salva e sobe o serviço
restaurar_arquivos() {
  local src="$1" f
  systemctl stop quasarfiles >/dev/null 2>&1
  for f in "${ARQS[@]}"; do [[ -e "$src/$f" ]] && cp -a "$src/$f" "$APP/$f"; done
  [[ -f "$src/quasarfiles.service" ]] && cp -a "$src/quasarfiles.service" "$UNIT"
  [[ -f "$src/sudoers" ]] && cp -a "$src/sudoers" "$SUDOERS"
  [[ -f "$src/quasarfiles.env" ]] && cp -a "$src/quasarfiles.env" "$ENVF"
  systemctl daemon-reload
  systemctl reset-failed quasarfiles >/dev/null 2>&1
  confere_sha "$src/bin/quasarfiles" "$APP/bin/quasarfiles" && ok "arquivos de $(basename "$src") restaurados" || erro "falha ao restaurar os arquivos"
  run "serviço iniciado" systemctl start quasarfiles
  esperar "versão restaurada respondendo" 60 saudavel "$(http_port)"
}

limpar_copias() {
  ls -1dt "$BACKUPS"/arquivos-* 2>/dev/null | tail -n +4 | xargs -r rm -rf
}

# ---------------- ajustes do Samba e do disco (instalar e atualizar) ----------------

DISCO_DADOS=/mnt/storage

# pacotes que versões novas passaram a usar (a atualização instala se faltar)
garantir_pacotes_novos() {
  local p falta=()
  for p in smbclient; do dpkg -s "$p" 2>/dev/null | grep -q "^Status: install ok installed" || falta+=("$p"); done
  if (( ${#falta[@]} == 0 )); then ok "pacotes necessários presentes"; return 0; fi
  precheck_apt
  run "lista de pacotes atualizada" apt-get update -q
  run_critico "pacotes instalados (${falta[*]}): login dos usuários do Samba no painel" apt-get install -y -q -o Dpkg::Options::=--force-confold "${falta[@]}"
}

# o painel precisa do grupo sambashare para enxergar as pastas dos compartilhamentos
garantir_grupo_painel() {
  if id -nG quasarfiles 2>/dev/null | tr ' ' '\n' | grep -qx sambashare; then ok "painel no grupo sambashare"
  else run "painel adicionado ao grupo sambashare" usermod -aG sambashare quasarfiles; fi
}

# protocolo mínimo SMB3, só quando o smb.conf não define um protocolo mínimo
garantir_smb3() {
  if grep -qiE '^\s*(server\s+)?min\s+protocol\s*=' "$SMBCONF"; then
    ok "protocolo mínimo já definido no smb.conf (mantido)"
    return 0
  fi
  awk 'BEGIN{d=0} {print} !d && tolower($0) ~ /^[ \t]*\[global\][ \t]*$/ {print "   server min protocol = SMB3"; d=1}' "$SMBCONF" > "$SMBCONF.qf"
  if grep -q 'server min protocol = SMB3' "$SMBCONF.qf" && testparm -s "$SMBCONF.qf" >/dev/null 2>&1; then
    install -d -m 0750 "$SMB_BACKUPS" && cp -p "$SMBCONF" "$SMB_BACKUPS/smb.conf.antes-smb3-$(date +%Y%m%d-%H%M%S)"
    cat "$SMBCONF.qf" > "$SMBCONF"; rm -f "$SMBCONF.qf"
    systemctl is-active --quiet smbd && smbcontrol all reload-config >/dev/null 2>&1
    ok "protocolo mínimo SMB3 ativado (Windows 8/Server 2012 ou mais novo)"
  else
    rm -f "$SMBCONF.qf"
    aviso "não consegui ativar SMB3 como mínimo; o Samba segue no padrão"
  fi
}

# /mnt/storage deve ser um disco montado (mp0/mp1 no Proxmox), não uma pasta no disco do sistema
checar_disco_dados() {
  if [[ ! -e "$DISCO_DADOS" ]]; then
    info "$DISCO_DADOS não existe: no Proxmox, adicione um ponto de montagem (Recursos → Adicionar → Ponto de montagem) com o caminho $DISCO_DADOS"
  elif mountpoint -q "$DISCO_DADOS"; then
    ok "$DISCO_DADOS é um disco montado ($(df -h --output=size "$DISCO_DADOS" | tail -1 | tr -d ' '))"
  else
    aviso "$DISCO_DADOS NÃO é um disco montado: os arquivos iriam para o disco do sistema. No Proxmox, adicione o ponto de montagem em $DISCO_DADOS"
  fi
}

# ---------------- verificação completa ----------------

# verificar_instalacao [versão esperada]
verificar_instalacao() {
  VERIF=1
  local esperada="${1:-}" porta; porta="$(http_port)"

  titulo "Verificando arquivos e permissões"
  local p; for p in samba smbclient sudo curl; do checa "pacote $p instalado" dpkg -s "$p"; done
  checa "usuário de sistema quasarfiles existe" id quasarfiles
  checa "grupo sambashare existe" getent group sambashare
  local v; v="$("$APP/bin/quasarfiles" version 2>/dev/null | awk '{print $3}')"
  if [[ -z "$v" ]]; then erro "o binário não respondeu a 'quasarfiles version'"
  elif [[ -n "$esperada" && "$v" != "$esperada" ]]; then erro "versão instalada $v, esperada $esperada"
  else ok "versão do binário: $v"; fi
  # A Central numera as versões por conta própria (NQ_PROJECT_VERSION); o que identifica o pacote é o commit.
  local cm; cm="$("$APP/bin/quasarfiles" version 2>/dev/null | awk '{print $4}' | tr -d '()')"
  if [[ -n "${NQ_COMMIT:-}" && -n "$cm" && "$cm" != dev ]]; then
    if [[ "$NQ_COMMIT" == "$cm"* ]]; then ok "pacote do commit certo ($cm = versão ${NQ_PROJECT_VERSION:-?} da Central)"
    else erro "o binário é do commit $cm, mas a Central mandou o commit ${NQ_COMMIT:0:7}: confira a Release build-${NQ_COMMIT:0:7}"; fi
  fi
  [[ "$(stat -c '%U:%a' "$APP/bin/qf-helper" 2>/dev/null)" == root:755 ]] && ok "helper pertence ao root (755)" || erro "permissões do helper erradas: $(stat -c '%U:%a' "$APP/bin/qf-helper" 2>&1)"
  [[ "$(stat -c '%a' "$SUDOERS" 2>/dev/null)" == 440 ]] && visudo -cf "$SUDOERS" >/dev/null 2>&1 && ok "regra sudo válida" || erro "arquivo $SUDOERS ausente ou inválido"
  checa "serviço pode chamar o helper via sudo" runuser -u quasarfiles -- sudo -n -l "$APP/bin/qf-helper"
  [[ "$(stat -c '%U:%G:%a' "$ENVF" 2>/dev/null)" == root:quasarfiles:640 ]] && ok "configuração $ENVF protegida (640)" || erro "permissões de $ENVF erradas: $(stat -c '%U:%G:%a' "$ENVF" 2>&1)"
  [[ "$(stat -c '%U' "$DATA" 2>/dev/null)" == quasarfiles ]] && ok "pasta de dados $DATA" || erro "pasta $DATA ausente ou com dono errado"
  id -nG quasarfiles 2>/dev/null | tr ' ' '\n' | grep -qx sambashare && ok "painel no grupo sambashare (enxerga as pastas)" || erro "o painel não está no grupo sambashare: usermod -aG sambashare quasarfiles && systemctl restart quasarfiles"
  checar_disco_dados

  titulo "Verificando o Samba"
  checa "serviço smbd ativo" systemctl is-active --quiet smbd
  checa "smbd habilitado no boot" systemctl is-enabled --quiet smbd
  local tp; tp="$(testparm -s "$SMBCONF" 2>&1 >/dev/null)"
  if grep -qiE 'unknown parameter|error loading' <<<"$tp"; then erro "smb.conf com problemas (testparm): $(grep -iE 'unknown parameter|error' <<<"$tp" | head -2 | tr '\n' ' ')"
  else ok "smb.conf válido (testparm)"; fi
  [[ "$(porta_dono 445 tcp)" == smbd ]] && ok "Samba escutando na porta 445" || erro "nada do Samba escutando na porta 445"
  local proto; proto="$(testparm -s --parameter-name='server min protocol' 2>/dev/null)"
  [[ "${proto^^}" == SMB3* ]] && ok "protocolo mínimo: $proto" || aviso "protocolo mínimo do Samba: ${proto:-padrão} (recomendado SMB3)"

  titulo "Verificando o painel Files-SMB"
  checa "serviço quasarfiles ativo" systemctl is-active --quiet quasarfiles
  checa "quasarfiles habilitado no boot" systemctl is-enabled --quiet quasarfiles
  local nr; nr="$(systemctl show -p NRestarts --value quasarfiles 2>/dev/null)"
  [[ "${nr:-0}" -le 3 ]] && ok "sem reinícios em série (NRestarts=${nr:-0})" || aviso "o serviço reiniciou ${nr} vezes (veja: journalctl -u quasarfiles)"
  [[ "$(porta_dono "$porta" tcp)" == quasarfiles ]] && ok "painel escutando na porta $porta" || erro "nada do Files-SMB escutando na porta $porta"
  local h; h="$(curl -fsS -m 5 "http://127.0.0.1:$porta/api/v1/health" 2>/dev/null)"
  [[ "$h" == *'"ok":true'* ]] && ok "API saudável" || erro "API não respondeu saudável: ${h:-sem resposta}"
  if [[ "$h" == *'"admin_configured":false'* ]]; then
    info "administrador ainda não criado: o primeiro acesso ao painel pede usuário e senha"
  fi
  local saude; saude="$(curl -sS -m 8 "http://127.0.0.1:$porta/api/health" 2>/dev/null)"
  if [[ "$saude" == *'"checks"'* ]]; then
    [[ "$saude" == *'"ok":true'* ]] && ok "saúde: Samba, configuração e dados" || aviso "a consulta de saúde aponta problema: $saude"
  fi
  local errs; errs="$(journalctl -u quasarfiles --since '-15min' -p err --no-pager -q 2>/dev/null | wc -l)"
  [[ "$errs" -eq 0 ]] && ok "sem erros no journal nos últimos 15 min" || aviso "$errs linha(s) de erro no journal (journalctl -u quasarfiles -p err)"
  VERIF=0
}

# ---------------- pacote a partir do repositório ----------------

REPO=Kallebe-Assis/Files-SMB
MANUT=/run/quasarfiles-manutencao      # existe enquanto a atualização troca a versão: o painel avisa e bloqueia
PASTA_BACKUP=/var/backups/files-smb

# do_repositorio PASTA: a pasta é o scripts/ de um clone (sem o binário), não o pacote pronto
do_repositorio() { [[ ! -e "$1/bin/quasarfiles" && -f "$1/../go.mod" && -d "$1/../cmd/quasarfiles" ]]; }

# url_da_release TAG|latest -> endereço do .tar.gz (vazio se a Release ainda não existe)
url_da_release() {
  # as Releases saem como pré-lançamento: /releases/latest não as mostra, a lista sim (a mais nova vem primeiro)
  local q="/tags/$1"; [[ "$1" == latest ]] && q="?per_page=10"
  curl -fsSL -m 20 -H 'Accept: application/vnd.github+json' "https://api.github.com/repos/$REPO/releases$q" 2>>"$QF_LOG" \
    | grep -oE "https://github\.com/$REPO/releases/download/build-[0-9a-f]+/quasarfiles-[0-9.]+-linux-amd64\.tar\.gz" | head -1
}

# achar_pacote RAIZ: define PACOTE_URL com o pacote pronto do commit clonado. Logo depois de um push o GitHub ainda
# está montando a Release: espera alguns minutos e, se ela não sair, usa a última publicada.
achar_pacote() {
  local raiz="$1" sha="" i
  PACOTE_URL=""
  command -v curl >/dev/null || { precheck_apt; run_critico "curl instalado" bash -c 'apt-get update -q && apt-get install -y -q curl ca-certificates'; }
  sha="$(git -c safe.directory='*' -C "$raiz" rev-parse HEAD 2>/dev/null | cut -c1-7)"
  if [[ "$sha" =~ ^[0-9a-f]{7}$ ]]; then
    for i in $(seq 1 "${QF_ESPERA_RELEASE:-20}"); do
      PACOTE_URL="$(url_da_release "build-$sha")"
      [[ -n "$PACOTE_URL" ]] && { ok "pacote do commit $sha encontrado na Release"; return 0; }
      [[ $i -eq 1 ]] && info "a Release do commit $sha ainda não saiu; aguardando até 5 min"
      sleep 15
    done
  fi
  PACOTE_URL="$(url_da_release latest)"
  [[ -n "$PACOTE_URL" ]] || { erro "não encontrei um pacote pronto em github.com/$REPO/releases. Confira a internet do servidor"; return 1; }
  aviso "não há pacote do commit ${sha:-atual}; usando a última versão publicada"
}

# baixar_pacote URL-ou-arquivo SCRIPT: define PKG_TMP (apagada no fim) e PKG_SCRIPT (o SCRIPT do pacote extraído)
baixar_pacote() {
  PKG_TMP="$(mktemp -d /tmp/quasarfiles-pacote.XXXXXX)"
  trap 'rm -rf "$PKG_TMP"' EXIT
  if [[ "$1" =~ ^https:// ]]; then
    run_critico "download de $1" curl -fL --retry 3 -m 600 -o "$PKG_TMP/pacote.tar.gz" "$1"
  else
    [[ -f "$1" ]] || { erro "arquivo não encontrado: $1"; exit 2; }
    run_critico "pacote copiado" cp "$1" "$PKG_TMP/pacote.tar.gz"
  fi
  gzip -t "$PKG_TMP/pacote.tar.gz" 2>/dev/null && ok "pacote íntegro (gzip -t)" || { erro "pacote corrompido"; exit 2; }
  run_critico "pacote extraído" tar -xzf "$PKG_TMP/pacote.tar.gz" -C "$PKG_TMP"
  PKG_SCRIPT="$(find "$PKG_TMP" -mindepth 2 -maxdepth 2 -name "$2" | head -1)"
  [[ -n "$PKG_SCRIPT" ]] || { erro "pacote inválido (sem $2)"; exit 2; }
}

# apagar_pacote_tmp: apaga a pasta temporária de quem chamou este script pelo baixar_pacote
apagar_pacote_tmp() { [[ "${QF_PKG_TMP:-}" == /tmp/quasarfiles-pacote.* ]] && rm -rf -- "$QF_PKG_TMP"; return 0; }

# ---------------- variáveis da instalação e da Central ----------------

# valor_seguro: o arquivo de configuração é lido pelo systemd e pelo bash do helper; nada de aspas, $ ou `
valor_seguro() { [[ "$1" != *[\"\'\$\`\\]* && "$1" != *$'\n'* ]]; }

# ler_env_repositorio ARQUIVO: exporta só as variáveis conhecidas de um .env (não executa o arquivo)
ler_env_repositorio() {
  [[ -f "$1" ]] || return 0
  local l k v
  while IFS= read -r l || [[ -n "$l" ]]; do
    l="${l%$'\r'}"
    [[ "$l" =~ ^(QF_HTTP_ADDR|QF_DOMAIN_ADDR|QF_ALLOWED_ROOTS|QF_TLS_CERT|QF_TLS_KEY)=(.*)$ ]] || continue
    k="${BASH_REMATCH[1]}"; v="${BASH_REMATCH[2]}"; v="${v#\"}"; v="${v%\"}"
    [[ -n "${!k:-}" ]] || export "$k=$v"
  done < "$1"
}

# gravar_central: chave e endereço entregues pela Central; usados só para o suporte por chamado
gravar_central() {
  if [[ "${NQ_LICENSE_KEY:-}" =~ ^[A-Za-z0-9_-]{16,128}$ ]]; then env_put QF_LICENSE_KEY "$NQ_LICENSE_KEY"; fi
  if [[ "${NQ_CENTRAL_URL:-}" =~ ^https?://[A-Za-z0-9.:/_-]+$ ]]; then env_put QF_CENTRAL_URL "${NQ_CENTRAL_URL%/}"; fi
  if [[ -n "$(env_get QF_LICENSE_KEY)" && -n "$(env_get QF_CENTRAL_URL)" ]]; then ok "suporte por chamado ligado à Central NQ"
  else info "suporte por chamado desligado: ele é ativado ao instalar ou atualizar pela Central NQ"; fi
}

# ---------------- avisar, bloquear e esperar (atualização) ----------------

iniciar_manutencao() { INICIO_MANUT=$SECONDS; printf '%s\n' "${1:-}" > "$MANUT" && chmod 0644 "$MANUT"; }
encerrar_manutencao() { rm -f "$MANUT"; }

# em_andamento PORTA -> quantas gravações (envios, cópias, exclusões) o painel está fazendo (vazio = não sei)
em_andamento() { curl -fsS -m 3 "http://127.0.0.1:$1/api/v1/health" 2>/dev/null | grep -oE '"busy":[0-9]+' | cut -d: -f2; }

# esperar_envios PORTA [minutos]: com a manutenção ligada nada novo começa; espera o que já estava andando
esperar_envios() {
  local porta="$1" max=$(( ${2:-10} * 30 )) i n dito=0
  for ((i = 0; i <= max; i++)); do
    n="$(em_andamento "$porta")"
    if [[ -z "$n" || "$n" == 0 ]]; then
      # as telas abertas consultam o aviso a cada 10 s: dá tempo de todas mostrarem antes de reiniciar
      while [[ -n "$n" ]] && (( SECONDS - ${INICIO_MANUT:-0} < 11 )); do sleep 1; done
      ok "nenhum envio em andamento"; return 0
    fi
    if [[ "$n" != "$dito" ]]; then info "esperando $n operação(ões) terminar(em)"; dito="$n"; fi
    (( i % 30 == 0 )) && touch "$MANUT"
    sleep 2
  done
  aviso "ainda havia $n operação(ões) depois de ${2:-10} min: a atualização seguiu, e o que não terminou precisa ser refeito"
}

# ---------------- compartilhamentos, backup e exclusão dos arquivos ----------------

raizes_permitidas() { local r; r="$(env_get QF_ALLOWED_ROOTS)"; echo "${r:-/mnt /srv /data}"; }

# pastas_compartilhadas: uma por linha, já resolvidas. Só pastas DENTRO das raízes permitidas (nunca a própria raiz)
pastas_compartilhadas() {
  local s p r real
  testparm -s "$SMBCONF" 2>/dev/null | sed -n 's/^\[\(.*\)\]$/\1/p' | while IFS= read -r s; do
    case "${s,,}" in global|homes|printers|'print$') continue ;; esac
    p="$(testparm -s --section-name="$s" --parameter-name=path "$SMBCONF" 2>/dev/null | head -1)"
    [[ "$p" == /* && -d "$p" ]] || continue
    real="$(realpath -e -- "$p")" || continue
    for r in $(raizes_permitidas); do
      r="${r%/}"
      [[ -n "$r" && "$real" == "$r"/?* ]] && { printf '%s\n' "$real"; break; }
    done
  done | sort -u
}

dentro_de() { [[ "$1" == "$2" || "$1" == "$2"/* ]]; }

# fazer_backup COM_ARQUIVOS(0|1) DESTINO: cria e confere o .tar.gz
fazer_backup() {
  local com="$1" dest="${2%/}" p tmp arq livre usado
  local -a pastas=() itens=()
  titulo "Preparando o backup"
  mapfile -t pastas < <(pastas_compartilhadas)
  [[ "$dest" == /?* && "$dest" != *$'\n'* && "/$dest/" != */../* ]] || { erro "pasta de destino inválida"; return 1; }
  dest="$(realpath -m -- "$dest")"
  local certo=0 r
  [[ "$dest" == "$PASTA_BACKUP" ]] && certo=1
  for r in $(raizes_permitidas); do dentro_de "$dest" "${r%/}" && certo=1; done
  [[ $certo -eq 1 ]] || { erro "escolha uma pasta dentro de: $(raizes_permitidas), ou $PASTA_BACKUP"; return 1; }
  for p in "${pastas[@]}"; do
    dentro_de "$dest" "$p" && { erro "o destino fica dentro de uma pasta compartilhada ($p). Escolha outro lugar"; return 1; }
    [[ "$com" == 1 ]] && dentro_de "$p" "$dest" && [[ "$dest" != "$PASTA_BACKUP" ]] && info "o destino $dest contém $p; o próprio backup fica fora da cópia"
  done
  mkdir -p -- "$dest" || { erro "não consegui criar $dest"; return 1; }
  usado=20480
  if [[ "$com" == 1 && ${#pastas[@]} -gt 0 ]]; then usado=$(( usado + $(du -sk -- "${pastas[@]}" 2>/dev/null | awk '{s+=$1} END{print s+0}') )); fi
  livre="$(df -Pk "$dest" | awk 'NR==2 {print $4}')"
  if (( livre < usado )); then erro "não cabe em $dest: precisa de até $((usado / 1024)) MB e há $((livre / 1024)) MB livres"; return 1; fi
  ok "espaço suficiente em $dest"

  titulo "Copiando"
  tmp="$(mktemp -d /var/tmp/files-smb-backup.XXXXXX)" || { erro "não consegui criar a pasta temporária"; return 1; }
  mkdir -p "$tmp/config"
  for p in "$ETC" "$DATA" "$SMBCONF" "$SMB_BACKUPS"; do [[ -e "$p" ]] && cp -a --parents -- "$p" "$tmp/config/"; done
  pdbedit -L -w > "$tmp/config/usuarios-samba.smbpasswd" 2>/dev/null || rm -f "$tmp/config/usuarios-samba.smbpasswd"
  getent passwd | awk -F: '$5=="quasarfiles"{print $1}' > "$tmp/config/contas-linux.txt"
  itens=(-C "$tmp" config)
  if [[ "$com" == 1 ]]; then for p in "${pastas[@]}"; do itens+=(-C / "${p#/}"); done; fi
  arq="$dest/files-smb-backup-$(date +%Y%m%d-%H%M%S).tar.gz"
  local rc=0
  ( umask 077; tar --exclude='files-smb-backup-*.tar.gz*' -czf "$arq.parcial" "${itens[@]}" ) 2>>"$QF_LOG" || rc=$?
  rm -rf -- "$tmp"
  # tar: 1 = algum arquivo mudou durante a cópia; 2 ou mais = falha
  if (( rc > 1 )); then rm -f -- "$arq.parcial"; erro "a cópia falhou (código $rc). Veja $QF_LOG"; return 1; fi
  (( rc == 1 )) && aviso "algum arquivo mudou durante a cópia e pode ter ido incompleto"
  ok "cópia terminada"

  titulo "Conferindo o backup"
  if ! tar -tzf "$arq.parcial" >/dev/null 2>>"$QF_LOG"; then rm -f -- "$arq.parcial"; erro "o arquivo gerado não passou na conferência"; return 1; fi
  mv -- "$arq.parcial" "$arq" && chmod 600 "$arq"
  ok "backup conferido: $(du -h -- "$arq" | cut -f1)"
  echo "::arquivo:: $arq"
  [[ $CENTRAL -eq 1 ]] || echo "  Arquivo: $arq"
}

# apagar_arquivos_compartilhados: esvazia as pastas compartilhadas. Confere todas antes de apagar a primeira; não segue
# atalhos nem entra em outro disco montado
apagar_arquivos_compartilhados() {
  local p m impede=0
  local -a pastas=()
  mapfile -t pastas < <(pastas_compartilhadas)
  (( ${#pastas[@]} )) || { info "nenhuma pasta compartilhada para esvaziar"; return 0; }
  for p in "${pastas[@]}"; do
    if [[ -n "$(find "$p" -xdev -name 'files-smb-backup-*.tar.gz' -print -quit 2>/dev/null)" ]]; then
      erro "há um backup do Files-SMB dentro de $p: tire-o de lá antes"; impede=1
    fi
    while IFS= read -r m; do
      [[ "$m" == "$p"/* ]] && { erro "há outro disco montado dentro de $p ($m): desmonte-o antes"; impede=1; }
    done < <(findmnt -rn -o TARGET 2>/dev/null | while IFS= read -r m; do printf '%b\n' "$m"; done)
  done
  (( impede == 0 )) || { info "nenhum arquivo foi apagado"; return 1; }
  for p in "${pastas[@]}"; do run "pasta $p esvaziada" find "$p" -xdev -mindepth 1 -delete; done
}
