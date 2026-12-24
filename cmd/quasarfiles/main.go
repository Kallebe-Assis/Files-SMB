// Comando quasarfiles: painel web leve para administrar o Samba.
//
//	quasarfiles serve [opções]        inicia o painel (padrão)
//	quasarfiles serve -demo           modo demonstração (não toca no sistema)
//	quasarfiles version               mostra a versão ("Files-SMB versão X (commit)")
//	quasarfiles set-admin -user NOME  troca o administrador/senha (senha pela entrada padrão)
//
// O administrador é criado na tela do primeiro acesso; set-admin serve para recuperar o acesso.
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/Kallebe-Assis/Files-SMB/internal/auth"
	"github.com/Kallebe-Assis/Files-SMB/internal/buildinfo"
	"github.com/Kallebe-Assis/Files-SMB/internal/support"
	"github.com/Kallebe-Assis/Files-SMB/internal/system"
	"github.com/Kallebe-Assis/Files-SMB/internal/update"
	"github.com/Kallebe-Assis/Files-SMB/internal/web"
)

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func main() {
	args := os.Args[1:]
	cmd := "serve"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		cmd, args = args[0], args[1:]
	}
	switch cmd {
	case "serve":
		serve(args)
	case "version", "--version":
		fmt.Printf("Files-SMB versão %s (%s)\n", buildinfo.Version, buildinfo.Commit)
	case "set-admin":
		setAdmin(args)
	default:
		fmt.Fprintln(os.Stderr, "uso: quasarfiles [serve|version|set-admin] [opções]")
		os.Exit(2)
	}
}

func setAdmin(args []string) {
	fs := flag.NewFlagSet("set-admin", flag.ExitOnError)
	user := fs.String("user", "admin", "nome do administrador")
	dataDir := fs.String("data-dir", env("QF_DATA_DIR", "/var/lib/quasarfiles"), "pasta de dados")
	fs.Parse(args)

	fmt.Fprint(os.Stderr, "Nova senha do administrador (mín. 8 caracteres): ")
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil && line == "" {
		log.Fatal("senha não informada")
	}
	pw := strings.TrimRight(line, "\r\n")
	if err := auth.SaveAdmin(filepath.Join(*dataDir, "admin.json"), *user, pw); err != nil {
		log.Fatal(err)
	}
	fmt.Fprintf(os.Stderr, "\nAdministrador %q salvo. Para encerrar as sessões abertas com a senha antiga: systemctl restart quasarfiles\n", *user)
}

func parseRoots(v string) []string {
	var roots []string
	for _, r := range strings.Fields(v) {
		if r = path.Clean(r); strings.HasPrefix(r, "/") && r != "/" {
			roots = append(roots, r)
		}
	}
	return roots
}

func serve(args []string) {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	listen := fs.String("listen", env("QF_HTTP_ADDR", ":8445"), "endereço:porta do painel")
	dataDir := fs.String("data-dir", env("QF_DATA_DIR", "/var/lib/quasarfiles"), "pasta de dados (admin.json, staging)")
	smbConf := fs.String("smb-conf", env("QF_SMB_CONF", "/etc/samba/smb.conf"), "caminho do smb.conf")
	helper := fs.String("helper", env("QF_HELPER", "/opt/quasarfiles/bin/qf-helper"), "helper executado via sudo")
	roots := fs.String("allowed-roots", env("QF_ALLOWED_ROOTS", "/mnt /srv /data"), "raízes permitidas para compartilhamentos")
	cert := fs.String("tls-cert", env("QF_TLS_CERT", ""), "certificado TLS (opcional)")
	key := fs.String("tls-key", env("QF_TLS_KEY", ""), "chave TLS (opcional)")
	demo := fs.Bool("demo", false, "modo demonstração: smb.conf local e sistema simulado")
	fs.Parse(args)

	listenSet := false
	fs.Visit(func(f *flag.Flag) { listenSet = listenSet || f.Name == "listen" })

	var sys system.System
	if *demo {
		*dataDir = "demo-data"
		if !listenSet {
			*listen = "127.0.0.1:8445"
		}
		var err error
		if sys, err = setupDemo(*dataDir); err != nil {
			log.Fatal(err)
		}
	} else {
		sys = &system.Real{
			HelperPath:  *helper,
			StagingPath: filepath.Join(*dataDir, "staging", "smb.conf.new"),
			ConfPath:    *smbConf,
		}
	}

	// Porta do acesso pelo domínio (Configurações). No demo, 8080 para não precisar de permissão.
	extraAddr := env("QF_DOMAIN_ADDR", ":80")
	if *demo {
		extraAddr = "127.0.0.1:8080"
	}
	allowed := parseRoots(*roots)
	if len(allowed) == 0 {
		log.Fatal("nenhuma raiz permitida válida em QF_ALLOWED_ROOTS")
	}
	updates := update.GitHub(&http.Client{Timeout: 20 * time.Second}, update.API)
	if *demo {
		updates = func(context.Context) ([]update.Release, error) {
			return []update.Release{{Version: "0.1.99", Commit: "abcdef0", Title: "Versão de exemplo do modo demonstração", Published: time.Now().Add(-2 * time.Hour)}}, nil
		}
	}
	desk := support.NewCentral(env("QF_CENTRAL_URL", ""), env("QF_LICENSE_KEY", ""), filepath.Join(*dataDir, "install-id"))
	if *demo {
		desk = support.NewDemo(support.User{ID: "painel-admin", Name: "admin"})
	}
	srv, err := web.New(web.Config{
		AllowedRoots:  allowed,
		SecureCookies: *cert != "",
		Demo:          *demo,
		AdminFile:     filepath.Join(*dataDir, "admin.json"),
		AdminsFile:    filepath.Join(*dataDir, "admins.json"),
		PermsFile:     filepath.Join(*dataDir, "permissoes.json"),
		SettingsFile:  filepath.Join(*dataDir, "settings.json"),
		ExtraAddr:     extraAddr,
		Updates:       updates,
		Support:       desk,
	}, sys)
	if err != nil {
		log.Fatal(err)
	}
	srv.StartAccess()

	httpSrv := &http.Server{
		Addr:              *listen,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      90 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    64 << 10,
	}
	scheme := "http"
	if *cert != "" {
		scheme = "https"
	}
	log.Printf("Files-SMB %s em %s://%s (demo=%v)", buildinfo.Version, scheme, *listen, *demo)
	go func() {
		var err error
		if *cert != "" {
			err = httpSrv.ListenAndServeTLS(*cert, *key)
		} else {
			err = httpSrv.ListenAndServe()
		}
		if !errors.Is(err, http.ErrServerClosed) {
			log.Fatal(err)
		}
	}()

	// Ao parar (systemctl stop, atualização), termina os envios e downloads em andamento antes de sair.
	sig, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	<-sig.Done()
	stop() // um segundo sinal encerra na hora
	log.Print("encerrando: esperando o que está em andamento")
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	srv.Shutdown(ctx)
	if err := httpSrv.Shutdown(ctx); err != nil {
		log.Printf("encerrado com pedidos em andamento: %v", err)
		return
	}
	log.Print("encerrado")
}

const demoConf = `# smb.conf de demonstração do Files-SMB
[global]
   workgroup = WORKGROUP
   server string = Servidor de arquivos
   server min protocol = SMB3
   map to guest = bad user
   use sendfile = yes

[Projetos]
   comment = Arquivos dos projetos da equipe
   path = /mnt/storage/projetos
   read only = no
   valid users = joao maria
   force group = sambashare
   create mask = 0664
   directory mask = 0775

[Backups]
   comment = Cópias de segurança
   path = /mnt/storage/backups
   read only = yes
   browseable = no
   valid users = joao

[Publico]
   path = /mnt/storage/publico
   guest ok = yes
   read only = no
`

// setupDemo prepara demo-data/ com um smb.conf de exemplo. O administrador é criado na tela do 1º acesso,
// como na instalação real (apague demo-data/ para recomeçar).
func setupDemo(dir string) (system.System, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	conf := filepath.Join(dir, "smb.conf")
	if _, err := os.Stat(conf); os.IsNotExist(err) {
		if err := os.WriteFile(conf, []byte(demoConf), 0o644); err != nil {
			return nil, err
		}
	}
	fsDir := filepath.Join(dir, "fs")
	if _, err := os.Stat(fsDir); os.IsNotExist(err) {
		if err := demoFiles(fsDir); err != nil {
			return nil, err
		}
	}
	return system.NewFake(conf, fsDir), nil
}

// demoFiles cria pastas e arquivos de exemplo para o navegador de arquivos do demo.
func demoFiles(fsDir string) error {
	files := map[string]int{
		"mnt/storage/projetos/Proposta comercial.docx":        48_000,
		"mnt/storage/projetos/Cronograma 2027.xlsx":           23_500,
		"mnt/storage/projetos/obra-centro/planta-baixa.pdf":   2_400_000,
		"mnt/storage/projetos/obra-centro/fotos/frente.jpg":   1_300_000,
		"mnt/storage/projetos/obra-centro/fotos/fundos.jpg":   1_150_000,
		"mnt/storage/projetos/obra-centro/memorial.txt":       6_200,
		"mnt/storage/backups/mikrotik-borda-2026-12-20.rsc":   18_400,
		"mnt/storage/backups/mikrotik-borda-2026-12-21.rsc":   18_450,
		"mnt/storage/backups/switch-core/running-config.txt":  31_000,
		"mnt/storage/backups/pve/vzdump-qemu-101.vma.zst.log": 4_100,
	}
	for name, size := range files {
		p := filepath.Join(fsDir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		line := []byte("Arquivo de exemplo do modo demonstração do Files-SMB.\n")
		data := make([]byte, 0, size)
		for len(data) < size {
			data = append(data, line...)
		}
		if err := os.WriteFile(p, data[:size], 0o644); err != nil {
			return err
		}
	}
	return nil
}
