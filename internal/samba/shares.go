// Package samba converte seções do smb.conf em compartilhamentos e valida
// o que vem do formulário antes de qualquer coisa ir para o arquivo.
package samba

import (
	"path"
	"regexp"
	"sort"
	"strings"

	"github.com/Kallebe-Assis/Files-SMB/internal/smbconf"
)

// Seções que o painel não gerencia como compartilhamento comum.
var reserved = map[string]bool{"global": true, "homes": true, "printers": true, "print$": true, "ipc$": true}

// IsReserved diz se o nome é de uma seção especial do Samba.
func IsReserved(name string) bool { return reserved[strings.ToLower(name)] }

// Share é um compartilhamento como o painel o enxerga.
type Share struct {
	Name       string
	Path       string
	Comment    string
	Available  bool
	Browseable bool
	ReadOnly   bool
	GuestOK    bool
	ValidUsers []string
	ForceUser  string
	ForceGroup string
	CreateMask string
	DirMask    string

	// Só lidos (o painel não altera): ajustes finos feitos à mão no smb.conf.
	InvalidUsers, ReadList, WriteList []string
}

// Sinônimos aceitos pelo Samba; o primeiro é o nome que o painel grava.
var (
	kPath       = []string{"path", "directory"}
	kComment    = []string{"comment"}
	kAvailable  = []string{"available"}
	kBrowseable = []string{"browseable", "browsable"}
	kReadOnly   = []string{"read only"}
	kWritable   = []string{"writable", "writeable", "write ok"}
	kGuest      = []string{"guest ok", "public"}
	kValidUsers = []string{"valid users"}
	kForceUser  = []string{"force user"}
	kForceGroup = []string{"force group", "group"}
	kCreateMask = []string{"create mask", "create mode"}
	kDirMask    = []string{"directory mask", "directory mode"}
	kInvalid    = []string{"invalid users"}
	kReadList   = []string{"read list"}
	kWriteList  = []string{"write list"}
)

// ShareGroup é o grupo usado para permitir escrita de vários usuários.
const ShareGroup = "sambashare"

// NewShare devolve os valores iniciais de um compartilhamento novo.
func NewShare() Share {
	return Share{Available: true, Browseable: true, ForceGroup: ShareGroup, CreateMask: "0664", DirMask: "0775"}
}

func parseBool(v string, def bool) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "yes", "true", "1", "on":
		return true
	case "no", "false", "0", "off":
		return false
	}
	return def
}

func yesno(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

// SplitList separa listas do smb.conf ("joao, maria" ou "joao maria"). Aspas protegem espaços: tanto
// "@Domain Users" quanto @"Domain Users" viram um item só, sem as aspas.
func SplitList(v string) []string {
	var out []string
	var b strings.Builder
	quoted := false
	flush := func() {
		if b.Len() > 0 {
			out = append(out, b.String())
			b.Reset()
		}
	}
	for _, r := range v {
		switch {
		case r == '"':
			quoted = !quoted
		case !quoted && (r == ',' || r == ' ' || r == '\t'):
			flush()
		default:
			b.WriteRune(r)
		}
	}
	flush()
	return out
}

// JoinList é o inverso de SplitList.
func JoinList(items []string) string {
	out := make([]string, len(items))
	for i, x := range items {
		if strings.ContainsAny(x, ", \t") {
			x = `"` + x + `"`
		}
		out[i] = x
	}
	return strings.Join(out, " ")
}

// FromSection lê um compartilhamento de uma seção.
func FromSection(s *smbconf.Section) Share {
	get := func(keys []string) string { v, _ := s.Get(keys...); return v }
	sh := Share{
		Name:       s.Name(),
		Path:       get(kPath),
		Comment:    get(kComment),
		Available:  true,
		Browseable: true,
		ReadOnly:   true,
		ValidUsers: SplitList(get(kValidUsers)),
		ForceUser:  get(kForceUser),
		ForceGroup: get(kForceGroup),
		CreateMask: get(kCreateMask),
		DirMask:    get(kDirMask),

		InvalidUsers: SplitList(get(kInvalid)),
		ReadList:     SplitList(get(kReadList)),
		WriteList:    SplitList(get(kWriteList)),
	}
	if v, ok := s.Get(kAvailable...); ok {
		sh.Available = parseBool(v, true)
	}
	if v, ok := s.Get(kBrowseable...); ok {
		sh.Browseable = parseBool(v, true)
	}
	if v, ok := s.Get(kGuest...); ok {
		sh.GuestOK = parseBool(v, false)
	}
	if k, v, ok := s.Lookup(append(append([]string{}, kReadOnly...), kWritable...)...); ok {
		b := parseBool(v, true)
		if smbconf.NormKey(k) == "readonly" {
			sh.ReadOnly = b
		} else {
			sh.ReadOnly = !b
		}
	}
	return sh
}

// ApplyTo grava o compartilhamento na seção, trocando sinônimos pelo nome
// padrão e removendo o que ficou vazio.
func (sh Share) ApplyTo(s *smbconf.Section) {
	setOrDel := func(keys []string, v string) {
		s.Del(keys[1:]...)
		if v == "" {
			s.Del(keys[0])
		} else {
			s.Set(keys[0], v)
		}
	}
	setOrDel(kPath, sh.Path)
	setOrDel(kComment, sh.Comment)
	setOrDel(kAvailable, yesno(sh.Available))
	setOrDel(kBrowseable, yesno(sh.Browseable))
	s.Del(kWritable...)
	s.Set("read only", yesno(sh.ReadOnly))
	setOrDel(kGuest, yesno(sh.GuestOK))
	users := ""
	if !sh.GuestOK {
		users = JoinList(sh.ValidUsers)
	}
	setOrDel(kValidUsers, users)
	setOrDel(kForceUser, sh.ForceUser)
	setOrDel(kForceGroup, sh.ForceGroup)
	setOrDel(kCreateMask, sh.CreateMask)
	setOrDel(kDirMask, sh.DirMask)
}

// List devolve os compartilhamentos comuns do documento, em ordem alfabética.
func List(d *smbconf.Document) []Share {
	var out []Share
	for _, s := range d.Sections() {
		if !IsReserved(s.Name()) {
			out = append(out, FromSection(s))
		}
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	return out
}

// MinProtocol devolve o protocolo mínimo configurado no [global].
func MinProtocol(d *smbconf.Document) string {
	if g := d.Section("global"); g != nil {
		if v, ok := g.Get("server min protocol", "min protocol"); ok && v != "" {
			return strings.ToUpper(v)
		}
	}
	return "SMB2_02 (padrão do Samba)"
}

// FieldErrors guarda mensagens de erro por campo do formulário.
type FieldErrors map[string]string

var (
	reShareName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,79}$`)
	// ReUser é o formato aceito para nomes de usuário e grupo do Linux.
	ReUser = regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,31}$`)
	reMask = regexp.MustCompile(`^[0-7]{3,4}$`)
)

// SafeValue recusa caracteres que poderiam quebrar o smb.conf (quebra de
// linha, controle, barra invertida no fim que vira continuação de linha).
func SafeValue(v string) bool {
	for _, r := range v {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return !strings.HasSuffix(v, "\\")
}

// UnderRoots diz se o caminho (já limpo) está dentro de uma das raízes.
func UnderRoots(p string, roots []string) bool {
	for _, r := range roots {
		if p == r || strings.HasPrefix(p, strings.TrimSuffix(r, "/")+"/") {
			return true
		}
	}
	return false
}

// Validate confere o compartilhamento vindo do formulário.
// original é o nome atual (vazio para novo); existing são os nomes já usados.
func Validate(sh Share, original string, existing []string, knownUsers map[string]bool, roots []string) FieldErrors {
	errs := FieldErrors{}

	switch {
	case !reShareName.MatchString(sh.Name):
		errs["name"] = "Use letras, números, ponto, hífen ou sublinhado, sem espaços (até 80)."
	case IsReserved(sh.Name):
		errs["name"] = "Este nome é reservado pelo Samba."
	default:
		for _, n := range existing {
			if strings.EqualFold(n, sh.Name) && !strings.EqualFold(n, original) {
				errs["name"] = "Já existe um compartilhamento com esse nome."
			}
		}
	}

	switch {
	case sh.Path == "":
		errs["path"] = "Informe o caminho da pasta."
	case !SafeValue(sh.Path) || strings.ContainsAny(sh.Path, `%"\`):
		errs["path"] = "O caminho contém caracteres não permitidos."
	case !strings.HasPrefix(sh.Path, "/"):
		errs["path"] = "Use um caminho absoluto, começando com /."
	case path.Clean(sh.Path) != sh.Path:
		errs["path"] = "Caminho inválido (sem “..”, “//” ou / no final). Sugestão: " + path.Clean(sh.Path)
	case !UnderRoots(sh.Path, roots):
		errs["path"] = "Só são permitidas pastas dentro de: " + strings.Join(roots, ", ")
	}

	if len(sh.Comment) > 200 || !SafeValue(sh.Comment) {
		errs["comment"] = "Descrição inválida (até 200 caracteres, sem quebras de linha)."
	}

	if !sh.GuestOK {
		for _, u := range sh.ValidUsers {
			if !knownUsers[u] {
				errs["users"] = "Usuário desconhecido: " + u
				break
			}
		}
	}

	if sh.ForceUser != "" && !ReUser.MatchString(sh.ForceUser) {
		errs["force_user"] = "Nome de usuário inválido."
	}
	if sh.ForceGroup != "" && !ReUser.MatchString(sh.ForceGroup) {
		errs["force_group"] = "Nome de grupo inválido."
	}
	if sh.CreateMask != "" && !reMask.MatchString(sh.CreateMask) {
		errs["create_mask"] = "Use o formato octal, ex.: 0664."
	}
	if sh.DirMask != "" && !reMask.MatchString(sh.DirMask) {
		errs["dir_mask"] = "Use o formato octal, ex.: 0775."
	}
	return errs
}
