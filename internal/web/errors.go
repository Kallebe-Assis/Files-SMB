package web

import (
	"crypto/rand"
	"encoding/hex"
	"log"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Kallebe-Assis/Files-SMB/internal/aviso"
)

// falha monta a mensagem de um erro para a tela. O detalhe técnico vai só para o registro
// (journalctl -u quasarfiles), com um código curto que também aparece na tela para o suporte encontrar.
func falha(oque string, err error) string {
	if t := aviso.Texto(err); t != "" {
		log.Printf("erro: %s: %v", oque, err)
		return oque + ": " + ponto(minuscula(t))
	}
	b := make([]byte, 3)
	_, _ = rand.Read(b)
	cod := strings.ToUpper(hex.EncodeToString(b))
	log.Printf("erro [%s]: %s: %v", cod, oque, err)
	return oque + ". Tente de novo; se continuar, informe o código " + cod + " ao suporte."
}

func ponto(s string) string {
	if s = strings.TrimSpace(s); s == "" || strings.ContainsAny(s[len(s)-1:], ".!?") {
		return s
	}
	return s + "."
}

func maiuscula(s string) string {
	r, n := utf8.DecodeRuneInString(s)
	return string(unicode.ToUpper(r)) + s[n:]
}

// minuscula baixa só a 1ª letra, sem mexer em siglas ("GitHub", "O painel" → "o painel").
func minuscula(s string) string {
	r, n := utf8.DecodeRuneInString(s)
	if r2, _ := utf8.DecodeRuneInString(s[n:]); unicode.IsUpper(r2) {
		return s
	}
	return string(unicode.ToLower(r)) + s[n:]
}

// recusada explica por que uma alteração do smb.conf não foi aplicada (out é a saída do testparm).
func recusada(out string, err error) string {
	log.Printf("smb.conf: saída da conferência: %s", strings.ReplaceAll(strings.TrimSpace(out), "\n", " | "))
	return falha("O Samba não aceitou a configuração, e tudo continua como estava", err)
}
