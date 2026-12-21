package auth

import (
	"testing"
	"time"
)

func TestPassword(t *testing.T) {
	h, err := HashPassword("senha-forte-123")
	if err != nil {
		t.Fatal(err)
	}
	if !VerifyPassword("senha-forte-123", h) {
		t.Fatal("senha certa recusada")
	}
	if VerifyPassword("senha-errada", h) || VerifyPassword("x", "lixo") {
		t.Fatal("senha errada aceita")
	}
}

func TestLimiter(t *testing.T) {
	l := NewLimiter(3, time.Minute)
	for i := 0; i < 3; i++ {
		l.Fail("1.2.3.4")
	}
	if b, _ := l.Blocked("1.2.3.4"); !b {
		t.Fatal("IP deveria estar bloqueado")
	}
	if b, _ := l.Blocked("5.6.7.8"); b {
		t.Fatal("outro IP bloqueado")
	}
}

func TestSessions(t *testing.T) {
	s := NewSessions(time.Minute, time.Hour)
	x := s.Create("admin", true)
	if s.Get(x.ID) == nil || s.Get("inexistente") != nil {
		t.Fatal("sessão errada")
	}
	s.Delete(x.ID)
	if s.Get(x.ID) != nil {
		t.Fatal("sessão não foi apagada")
	}
}
