// Package auth cuida do login do administrador do painel: hash de senha,
// sessões em memória e bloqueio de tentativas repetidas.
package auth

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const iterations = 600_000

var b64 = base64.RawStdEncoding

// HashPassword gera "pbkdf2-sha256$iterações$sal$hash" (só biblioteca padrão).
func HashPassword(pw string) (string, error) {
	salt := make([]byte, 16)
	rand.Read(salt)
	key, err := pbkdf2.Key(sha256.New, pw, salt, iterations, 32)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("pbkdf2-sha256$%d$%s$%s", iterations, b64.EncodeToString(salt), b64.EncodeToString(key)), nil
}

// VerifyPassword confere a senha em tempo constante.
func VerifyPassword(pw, encoded string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 4 || parts[0] != "pbkdf2-sha256" {
		return false
	}
	iter, err := strconv.Atoi(parts[1])
	if err != nil || iter < 1 {
		return false
	}
	salt, err1 := b64.DecodeString(parts[2])
	want, err2 := b64.DecodeString(parts[3])
	if err1 != nil || err2 != nil {
		return false
	}
	got, err := pbkdf2.Key(sha256.New, pw, salt, iter, len(want))
	return err == nil && subtle.ConstantTimeCompare(got, want) == 1
}

// Admin é a credencial guardada em admin.json.
type Admin struct {
	User string `json:"user"`
	Hash string `json:"hash"`
}

// LoadAdmin lê a credencial (relida a cada login, sem reiniciar o painel).
func LoadAdmin(path string) (*Admin, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var a Admin
	if err := json.Unmarshal(b, &a); err != nil {
		return nil, err
	}
	if a.User == "" || a.Hash == "" {
		return nil, errors.New("admin.json incompleto")
	}
	return &a, nil
}

// SaveAdmin grava a credencial com permissão 0600.
func SaveAdmin(path, user, password string) error {
	if len(password) < 8 {
		return errors.New("a senha precisa de pelo menos 8 caracteres")
	}
	h, err := HashPassword(password)
	if err != nil {
		return err
	}
	b, _ := json.MarshalIndent(Admin{User: user, Hash: h}, "", "  ")
	tmp := filepath.Join(filepath.Dir(path), ".admin.json.tmp")
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// ErrAdminExists indica que o administrador já foi criado.
var ErrAdminExists = errors.New("o administrador já foi criado")

// AdminExists diz se já há administrador configurado.
func AdminExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// CreateAdminOnce cria o administrador do 1º acesso. Usa O_EXCL: se dois navegadores tentarem ao mesmo
// tempo, só o primeiro consegue; depois disso a tela de criação deixa de existir.
func CreateAdminOnce(path, user, password string) error {
	if len(password) < 8 {
		return errors.New("a senha precisa de pelo menos 8 caracteres")
	}
	h, err := HashPassword(password)
	if err != nil {
		return err
	}
	b, _ := json.MarshalIndent(Admin{User: user, Hash: h}, "", "  ")
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, os.ErrExist) {
		return ErrAdminExists
	}
	if err != nil {
		return err
	}
	if _, err := f.Write(b); err != nil {
		f.Close()
		os.Remove(path)
		return err
	}
	return f.Close()
}

// Session é uma sessão de login.
type Session struct {
	ID       string
	User     string
	Local    bool // conta do painel (administrador do 1º acesso); false = usuário do Samba
	CSRF     string
	created  time.Time
	lastSeen time.Time
}

// Sessions guarda as sessões em memória (reiniciar o painel desloga todos).
type Sessions struct {
	mu   sync.Mutex
	m    map[string]*Session
	idle time.Duration
	max  time.Duration
}

// NewSessions cria o armazenamento com tempo ocioso e duração máxima.
func NewSessions(idle, max time.Duration) *Sessions {
	return &Sessions{m: map[string]*Session{}, idle: idle, max: max}
}

func token() string {
	b := make([]byte, 32)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// Create abre uma sessão nova.
func (s *Sessions) Create(user string, local bool) *Session {
	now := time.Now()
	sess := &Session{ID: token(), User: user, Local: local, CSRF: token(), created: now, lastSeen: now}
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, old := range s.m { // limpeza oportunista
		if s.expired(old, now) {
			delete(s.m, id)
		}
	}
	s.m[sess.ID] = sess
	return sess
}

func (s *Sessions) expired(x *Session, now time.Time) bool {
	return now.Sub(x.lastSeen) > s.idle || now.Sub(x.created) > s.max
}

// Get devolve a sessão válida e renova o tempo ocioso.
func (s *Sessions) Get(id string) *Session {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, ok := s.m[id]
	if !ok {
		return nil
	}
	now := time.Now()
	if s.expired(sess, now) {
		delete(s.m, id)
		return nil
	}
	sess.lastSeen = now
	return sess
}

// Delete encerra a sessão.
func (s *Sessions) Delete(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.m, id)
}

// Limiter bloqueia um IP depois de várias senhas erradas.
type Limiter struct {
	mu    sync.Mutex
	max   int
	block time.Duration
	m     map[string]*limitEntry
}

type limitEntry struct {
	fails int
	until time.Time
}

// NewLimiter bloqueia por "block" depois de "max" falhas seguidas.
func NewLimiter(max int, block time.Duration) *Limiter {
	return &Limiter{max: max, block: block, m: map[string]*limitEntry{}}
}

// Blocked diz se o IP está bloqueado e por quanto tempo ainda.
func (l *Limiter) Blocked(ip string) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if e, ok := l.m[ip]; ok {
		if left := time.Until(e.until); left > 0 {
			return true, left
		}
	}
	return false, 0
}

// Fail registra uma senha errada.
func (l *Limiter) Fail(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	e, ok := l.m[ip]
	if !ok {
		e = &limitEntry{}
		l.m[ip] = e
	}
	e.fails++
	if e.fails >= l.max {
		e.fails = 0
		e.until = time.Now().Add(l.block)
	}
}

// Reset limpa o contador após um login certo.
func (l *Limiter) Reset(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.m, ip)
}

// DeleteOthers encerra as outras sessões da mesma conta (troca da própria senha) e mantém a atual.
func (s *Sessions) DeleteOthers(cur *Session) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, x := range s.m {
		if id != cur.ID && x.User == cur.User && x.Local == cur.Local {
			delete(s.m, id)
		}
	}
}

// DeleteUser encerra todas as sessões de um usuário (removido, bloqueado ou com a senha trocada).
func (s *Sessions) DeleteUser(user string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, x := range s.m {
		if x.User == user && !x.Local {
			delete(s.m, id)
		}
	}
}
