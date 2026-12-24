package web

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/Kallebe-Assis/Files-SMB/internal/auth"
	"github.com/Kallebe-Assis/Files-SMB/internal/buildinfo"
)

// Durante a atualização (feita aqui ou pela Central), o atualizar.sh avisa por um arquivo em /run. Enquanto ele
// existe, todas as telas mostram o aviso e nada novo começa; o que já estava andando (envios, movimentações e
// exclusões) termina antes de o painel reiniciar.

// loteTTL: um envio de vários arquivos chega em um pedido por arquivo. Entre um e outro, a lista continua "viva".
const loteTTL = 6 * time.Second

type atividade struct {
	mu       sync.Mutex
	n        int                  // gravações andando agora
	lotes    map[string]time.Time // listas de envio em andamento (última atividade)
	fechando bool                 // o serviço está parando
}

// comeca registra uma gravação; chame a função devolvida quando ela terminar. lote ("" = nenhum) é a lista de envio.
func (a *atividade) comeca(lote string) func() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.n++
	return func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		a.n--
		if lote != "" {
			if a.lotes == nil {
				a.lotes = map[string]time.Time{}
			}
			a.lotes[lote] = time.Now()
		}
	}
}

func (a *atividade) fimDoLote(lote string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.lotes, lote)
}

func (a *atividade) loteVivo(lote string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	t, ok := a.lotes[lote]
	return ok && time.Since(t) < loteTTL
}

// ocupado é quantas gravações ou listas de envio ainda não terminaram.
func (a *atividade) ocupado() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	for k, t := range a.lotes {
		if time.Since(t) >= loteTTL {
			delete(a.lotes, k)
		}
	}
	return max(a.n, len(a.lotes))
}

// manutencao diz se há uma atualização trocando a versão agora.
func (s *Server) manutencao() (versao string, sim bool) {
	s.ativ.mu.Lock()
	fechando := s.ativ.fechando
	s.ativ.mu.Unlock()
	v, on := s.sys.Maintenance()
	return v, on || fechando
}

const msgManutencao = "O painel está sendo atualizado e volta em instantes. Nada foi alterado: repita a ação quando ele voltar."

// loteDe identifica a lista de envio de um pedido ("" = pedido avulso). O nome vem do navegador; a sessão o torna único.
func loteDe(r *http.Request, sess *auth.Session) string {
	l := r.URL.Query().Get("lote")
	if l == "" || len(l) > 64 {
		return ""
	}
	return sess.ID + "|" + l
}

// bloqueado responde ao pedido que não pode começar durante a atualização.
func (s *Server) bloqueado(w http.ResponseWriter, r *http.Request, sess *auth.Session) bool {
	if r.Method != http.MethodPost || r.URL.Path == "/logout" {
		return false
	}
	if _, on := s.manutencao(); !on {
		return false
	}
	if l := loteDe(r, sess); r.URL.Path == "/files/upload" && l != "" && s.ativ.loteVivo(l) {
		return false // lista que já estava sendo enviada: termina
	}
	w.Header().Set("Retry-After", "30")
	if r.URL.Path == "/files/upload" || r.URL.Path == "/files/upload/conflicts" {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Connection", "close") // não espera chegar o corpo de um arquivo que não será gravado
		w.WriteHeader(http.StatusServiceUnavailable)
		json.NewEncoder(w).Encode(uploadReply{Error: msgManutencao})
		return true
	}
	http.Error(w, msgManutencao, http.StatusServiceUnavailable)
	return true
}

// aviso é consultado por todas as telas abertas. Não exige sessão nem a renova, e não revela nada além da versão.
func (s *Server) aviso(w http.ResponseWriter, _ *http.Request) {
	v, on := s.manutencao()
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{"atualizando": on, "para": v, "versao": buildinfo.Version})
}

// Shutdown para de aceitar gravações novas e fecha a porta extra, esperando o que estiver andando.
func (s *Server) Shutdown(ctx context.Context) {
	s.ativ.mu.Lock()
	s.ativ.fechando = true
	s.ativ.mu.Unlock()
	s.extraMu.Lock()
	extra := s.extra
	s.extraMu.Unlock()
	if extra != nil {
		_ = extra.Shutdown(ctx)
	}
}

// ---------- Saúde ----------

type saude struct {
	mu   sync.Mutex
	at   time.Time
	resp map[string]string
}

// conferir testa o que o painel precisa para funcionar. O resultado vale 5 s: a rota é aberta e não pode virar
// uma forma de sobrecarregar o servidor.
func (s *Server) conferir(ctx context.Context) map[string]string {
	s.saude.mu.Lock()
	defer s.saude.mu.Unlock()
	if time.Since(s.saude.at) < 5*time.Second {
		return s.saude.resp
	}
	res := map[string]string{"samba": "ok", "configuracao": "ok", "dados": "ok"}
	if st := s.sys.ServiceStatus(ctx).Smbd; st != "active" {
		res["samba"] = "parado"
	}
	if doc, err := s.loadConf(ctx); err != nil || doc.Section("global") == nil {
		log.Printf("saúde: smb.conf ilegível ou sem [global]: %v", err)
		res["configuracao"] = "falha"
	}
	if err := gravavel(filepath.Dir(s.cfg.AdminFile)); err != nil {
		log.Printf("saúde: pasta de dados: %v", err)
		res["dados"] = "falha"
	}
	s.saude.at, s.saude.resp = time.Now(), res
	return res
}

func gravavel(dir string) error {
	f, err := os.CreateTemp(dir, ".saude-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err := f.WriteString("ok"); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// healthCheck responde 200 só se tudo que o painel usa está funcionando; senão 503 e qual parte falhou.
func (s *Server) healthCheck(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	res, ok := s.conferir(ctx), true
	for _, v := range res {
		ok = ok && v == "ok"
	}
	w.Header().Set("Content-Type", "application/json")
	if !ok {
		w.WriteHeader(http.StatusServiceUnavailable)
	}
	json.NewEncoder(w).Encode(map[string]any{"ok": ok, "version": buildinfo.Version, "checks": res})
}
