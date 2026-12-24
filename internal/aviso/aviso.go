// Package aviso separa o que a pessoa lê na tela do detalhe técnico, que vai só para o registro do servidor.
package aviso

import "errors"

// Erro tem um texto pronto para a tela e, se houver, a causa técnica.
type Erro struct {
	Texto string
	Causa error
}

// Novo cria um erro só com texto para a tela.
func Novo(texto string) *Erro { return &Erro{Texto: texto} }

func (e *Erro) Error() string {
	if e.Causa != nil {
		return e.Texto + ": " + e.Causa.Error()
	}
	return e.Texto
}

func (e *Erro) Unwrap() error { return e.Causa }

// Texto devolve a mensagem para a tela ("" = o erro só tem detalhe técnico).
func Texto(err error) string {
	var e *Erro
	if errors.As(err, &e) {
		return e.Texto
	}
	return ""
}
