package support

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Kallebe-Assis/Files-SMB/internal/aviso"
)

const key = "chave-de-teste-com-32-caracteres"

func TestAssinaturaEAnexo(t *testing.T) {
	var srv *httptest.Server
	var opened map[string]any
	installs := map[string]bool{}
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if r.URL.Path == "/arquivo" {
			if r.Method != "PUT" || string(body) != "conteúdo" || r.Header.Get("X-Teste") != "1" {
				t.Errorf("envio do anexo: %s %q", r.Method, body)
			}
			return
		}
		bh := sha256.Sum256(body)
		mac := hmac.New(sha256.New, []byte(key))
		fmt.Fprintf(mac, "POST\n%s\n%s\n%s\n%s", r.URL.Path, r.Header.Get("X-NQ-Timestamp"), r.Header.Get("X-NQ-Nonce"), hex.EncodeToString(bh[:]))
		kh := sha256.Sum256([]byte(key))
		if r.Header.Get("X-NQ-Signature") != hex.EncodeToString(mac.Sum(nil)) || r.Header.Get("X-NQ-Key-Id") != hex.EncodeToString(kh[:])[:16] {
			t.Error("assinatura errada")
		}
		if strings.Contains(string(body), key) {
			t.Error("a chave não pode ir no corpo")
		}
		var in map[string]any
		_ = json.Unmarshal(body, &in)
		installs[in["install_id"].(string)] = true
		switch filepath.Base(r.URL.Path) {
		case "anexo":
			fmt.Fprintf(w, `{"anexo_id":"a1","upload_url":"%s/arquivo","metodo":"PUT","cabecalhos":{"X-Teste":"1"}}`, srv.URL)
		case "abrir":
			opened = in
			w.WriteHeader(201)
			io.WriteString(w, `{"id":"t1","numero":7,"status":"aberto"}`)
		case "listar":
			if in["cursor"] == nil {
				io.WriteString(w, `{"dados":[{"id":"1","solicitante":{"id_externo":"nq:x:smb-joao"}}],"proximo_cursor":"c2"}`)
			} else {
				io.WriteString(w, `{"dados":[{"id":"2"}],"proximo_cursor":null}`)
			}
		case "responder":
			w.WriteHeader(422)
			io.WriteString(w, `{"erro":{"codigo":"x","mensagem":"Chamado encerrado."}}`)
		case "ver":
			w.WriteHeader(404)
		default:
			w.WriteHeader(401)
			io.WriteString(w, `{"error":"chave de licença desconhecida"}`)
		}
	}))
	defer srv.Close()
	c, u, ctx := NewCentral(srv.URL+"/", key, filepath.Join(t.TempDir(), "id")), User{ID: "smb-joao", Name: "joao"}, context.Background()

	id, err := c.Upload(ctx, u, "a.txt", "text/plain", int64(len("conteúdo")), strings.NewReader("conteúdo"))
	if err != nil || id != "a1" {
		t.Fatalf("anexo: %q %v", id, err)
	}
	if id, err = c.Open(ctx, u, NewTicket{Subject: "s", Category: "bug", Message: "m", Files: []string{"a1"}}); err != nil || id != "t1" || opened["prioridade"] != "alta" {
		t.Fatalf("abrir: %q %v %v", id, err, opened)
	}
	list, err := c.List(ctx, u)
	if err != nil || len(list) != 2 || !list[0].OwnedBy("smb-joao") || list[0].OwnedBy("joao") || list[1].OwnedBy("") {
		t.Fatalf("listar: %+v %v", list, err)
	}
	if err := c.Reply(ctx, u, "t1", "x", nil); aviso.Texto(err) != "Chamado encerrado." {
		t.Errorf("recusa com mensagem: %v", err)
	}
	if _, err := c.Get(ctx, u, "t1"); !errors.Is(err, ErrNotFound) {
		t.Errorf("ver: %v", err)
	}
	if err := c.Rate(ctx, u, "t1", 5, ""); !errors.Is(err, ErrUnavailable) || aviso.Texto(err) != "" {
		t.Errorf("401 deve virar indisponível, sem detalhe na tela: %v", err)
	}
	if len(installs) != 1 {
		t.Errorf("a identificação da instalação mudou entre chamadas: %v", installs)
	}
	if NewCentral("", key, "") != nil || NewCentral("http://x", "", "") != nil {
		t.Error("sem endereço ou chave o suporte fica desligado")
	}
}
