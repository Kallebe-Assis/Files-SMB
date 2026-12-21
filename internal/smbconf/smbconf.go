// Package smbconf lê e escreve o smb.conf preservando comentários, ordem e
// formatação das linhas que não foram alteradas.
package smbconf

import (
	"bufio"
	"io"
	"strings"
)

// Line é uma linha lógica do arquivo (linhas com "\" no fim são unidas).
type Line struct {
	raw   string
	key   string
	value string
	param bool
	dirty bool
}

// Section é um bloco [nome] e suas linhas.
type Section struct {
	name    string
	header  string
	renamed bool
	lines   []*Line
}

// Document é o smb.conf inteiro.
type Document struct {
	preamble []*Line
	sections []*Section
}

// NormKey normaliza o nome de um parâmetro como o Samba faz: sem diferença
// entre maiúsculas/minúsculas e ignorando espaços e sublinhados.
func NormKey(k string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(k) {
		if r == ' ' || r == '\t' || r == '_' {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

func isComment(t string) bool { return strings.HasPrefix(t, "#") || strings.HasPrefix(t, ";") }

// Parse lê um smb.conf.
func Parse(r io.Reader) (*Document, error) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	doc := &Document{}
	var cur *Section

	add := func(l *Line) {
		if cur == nil {
			doc.preamble = append(doc.preamble, l)
		} else {
			cur.lines = append(cur.lines, l)
		}
	}
	handle := func(phys []string) {
		raw := strings.Join(phys, "\n")
		parts := make([]string, 0, len(phys))
		for _, p := range phys {
			p = strings.TrimSpace(p)
			p = strings.TrimSpace(strings.TrimSuffix(p, "\\"))
			parts = append(parts, p)
		}
		t := strings.TrimSpace(strings.Join(parts, " "))
		switch {
		case strings.HasPrefix(t, "[") && strings.Contains(t, "]"):
			name := strings.TrimSpace(t[1:strings.Index(t, "]")])
			cur = &Section{name: name, header: raw}
			doc.sections = append(doc.sections, cur)
		case t == "" || isComment(t):
			add(&Line{raw: raw})
		default:
			if i := strings.Index(t, "="); i > 0 {
				add(&Line{raw: raw, key: strings.TrimSpace(t[:i]), value: strings.TrimSpace(t[i+1:]), param: true})
			} else {
				add(&Line{raw: raw})
			}
		}
	}

	var buf []string
	for sc.Scan() {
		text := strings.TrimRight(sc.Text(), "\r")
		buf = append(buf, text)
		first := strings.TrimSpace(buf[0])
		if strings.HasSuffix(strings.TrimSpace(text), "\\") && !isComment(first) {
			continue
		}
		handle(buf)
		buf = nil
	}
	if len(buf) > 0 {
		handle(buf)
	}
	return doc, sc.Err()
}

// Sections devolve as seções na ordem do arquivo.
func (d *Document) Sections() []*Section { return d.sections }

// Section procura uma seção pelo nome (sem diferenciar maiúsculas).
func (d *Document) Section(name string) *Section {
	for _, s := range d.sections {
		if strings.EqualFold(s.name, name) {
			return s
		}
	}
	return nil
}

// AddSection cria uma seção no fim do arquivo, separada por uma linha em branco.
func (d *Document) AddSection(name string) *Section {
	if n := len(d.sections); n > 0 {
		last := d.sections[n-1]
		if k := len(last.lines); k == 0 || strings.TrimSpace(last.lines[k-1].raw) != "" || last.lines[k-1].param {
			last.lines = append(last.lines, &Line{})
		}
	} else if k := len(d.preamble); k > 0 && strings.TrimSpace(d.preamble[k-1].raw) != "" {
		d.preamble = append(d.preamble, &Line{})
	}
	s := &Section{name: name, renamed: true}
	d.sections = append(d.sections, s)
	return s
}

// EnsureFirst devolve a seção pedida; se não existir, cria no início do arquivo.
func (d *Document) EnsureFirst(name string) *Section {
	if s := d.Section(name); s != nil {
		return s
	}
	s := &Section{name: name, renamed: true, lines: []*Line{{}}}
	d.sections = append([]*Section{s}, d.sections...)
	return s
}

// RemoveSection apaga a seção e devolve se ela existia.
func (d *Document) RemoveSection(name string) bool {
	for i, s := range d.sections {
		if strings.EqualFold(s.name, name) {
			d.sections = append(d.sections[:i], d.sections[i+1:]...)
			return true
		}
	}
	return false
}

// Name é o nome da seção, sem colchetes.
func (s *Section) Name() string { return s.name }

// Rename troca o nome da seção.
func (s *Section) Rename(n string) { s.name, s.renamed = n, true }

func normSet(keys []string) map[string]bool {
	m := make(map[string]bool, len(keys))
	for _, k := range keys {
		m[NormKey(k)] = true
	}
	return m
}

// Lookup devolve a última ocorrência de qualquer uma das chaves (o Samba
// considera a última), com o nome da chave como está no arquivo.
func (s *Section) Lookup(keys ...string) (key, value string, ok bool) {
	want := normSet(keys)
	for _, l := range s.lines {
		if l.param && want[NormKey(l.key)] {
			key, value, ok = l.key, l.value, true
		}
	}
	return
}

// Get é Lookup sem o nome da chave.
func (s *Section) Get(keys ...string) (string, bool) {
	_, v, ok := s.Lookup(keys...)
	return v, ok
}

// Set define um parâmetro: atualiza a primeira ocorrência, apaga duplicadas
// e, se não houver, insere depois do último parâmetro da seção.
func (s *Section) Set(key, value string) {
	nk := NormKey(key)
	kept := s.lines[:0:0]
	done := false
	for _, l := range s.lines {
		if l.param && NormKey(l.key) == nk {
			if done {
				continue
			}
			if l.value != value {
				l.value, l.dirty = value, true
			}
			done = true
		}
		kept = append(kept, l)
	}
	s.lines = kept
	if done {
		return
	}
	idx := -1
	for i, l := range s.lines {
		if l.param {
			idx = i
		}
	}
	if idx == -1 {
		for i, l := range s.lines {
			if strings.TrimSpace(l.raw) != "" {
				idx = i
			}
		}
	}
	idx++
	nl := &Line{key: key, value: value, param: true, dirty: true}
	s.lines = append(s.lines[:idx], append([]*Line{nl}, s.lines[idx:]...)...)
}

// Del remove todas as ocorrências das chaves.
func (s *Section) Del(keys ...string) {
	if len(keys) == 0 {
		return
	}
	want := normSet(keys)
	kept := s.lines[:0:0]
	for _, l := range s.lines {
		if l.param && want[NormKey(l.key)] {
			continue
		}
		kept = append(kept, l)
	}
	s.lines = kept
}

func writeLine(b *strings.Builder, l *Line) {
	if l.dirty {
		b.WriteString("   " + l.key + " = " + l.value + "\n")
		return
	}
	b.WriteString(l.raw + "\n")
}

// String gera o conteúdo do arquivo.
func (d *Document) String() string {
	var b strings.Builder
	for _, l := range d.preamble {
		writeLine(&b, l)
	}
	for _, s := range d.sections {
		if s.renamed || s.header == "" {
			b.WriteString("[" + s.name + "]\n")
		} else {
			b.WriteString(s.header + "\n")
		}
		for _, l := range s.lines {
			writeLine(&b, l)
		}
	}
	return b.String()
}
