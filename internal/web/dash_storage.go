package web

import (
	"fmt"
	"net/http"
	"sort"

	"github.com/Kallebe-Assis/Files-SMB/internal/auth"
	"github.com/Kallebe-Assis/Files-SMB/internal/files"
)

// Armazenamento da visão geral: um cartão por disco (gráfico de rosca + barras por compartilhamento)
// e o espaço por tipo de arquivo. Carregado depois da página, porque soma os índices.

type shareBar struct {
	Name    string
	Bytes   int64
	Width   string // largura da barra (0–100) em relação ao disco
	Partial bool
	Err     string
}

type diskCard struct {
	Mount             string
	System            bool // é o disco do sistema (/)
	Total, Used, Free uint64
	Pct               int
	Dash              string // stroke-dasharray do gráfico de rosca
	Level             string // "" | warn | bad
	Shares            []shareBar
	Other             uint64 // usado no disco fora dos compartilhamentos
	OtherWidth        string
	Err               string
}

type kindBar struct {
	files.KindTotal
	Width string
	Pct   int
}

type storageData struct {
	Disks []diskCard
	Kinds []kindBar
	Bytes int64
}

func pctStr(part, whole float64) string {
	if whole <= 0 || part <= 0 {
		return "0"
	}
	return fmt.Sprintf("%.2f", min(100, part*100/whole))
}

func (s *Server) dashStorage(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	ctx, cancel := ctxFor(r)
	defer cancel()
	shares, err := s.visibleShares(ctx, sess)
	if err != nil {
		http.Error(w, "Não foi possível ler o smb.conf.", http.StatusInternalServerError)
		return
	}
	var d storageData
	byMount := map[string]*diskCard{}
	var order []string
	kinds := map[string]*files.KindTotal{}

	for _, sh := range shares {
		mount := s.sys.MountPoint(sh.Path)
		if mount == "" {
			mount = sh.Path
		}
		c := byMount[mount]
		if c == nil {
			c = &diskCard{Mount: mount, System: mount == "/"}
			if total, free, err := s.sys.DiskUsage(sh.Path); err != nil {
				c.Err = falha("Não foi possível medir este disco", err)
			} else if total > 0 {
				c.Total, c.Free, c.Used = total, free, total-free
				c.Pct = int(c.Used * 100 / total)
			}
			byMount[mount] = c
			order = append(order, mount)
		}
		bar := shareBar{Name: sh.Name}
		root, msg := s.rootOf(sh)
		if root == "" {
			bar.Err = msg
		} else if idx, err := s.shareIndex(root); err != nil {
			bar.Err = falha("Não foi possível medir a pasta", err)
		} else {
			bar.Bytes, bar.Partial = idx.Totals.Bytes, idx.Totals.Partial
			d.Bytes += bar.Bytes
			for _, k := range idx.ByKind() {
				if kinds[k.ID] == nil {
					kinds[k.ID] = &files.KindTotal{ID: k.ID, Label: k.Label}
				}
				kinds[k.ID].Files += k.Files
				kinds[k.ID].Bytes += k.Bytes
			}
		}
		c.Shares = append(c.Shares, bar)
	}

	sort.Strings(order)
	for _, m := range order {
		c := byMount[m]
		var inShares uint64
		for i := range c.Shares {
			c.Shares[i].Width = pctStr(float64(c.Shares[i].Bytes), float64(c.Total))
			inShares += uint64(max(c.Shares[i].Bytes, 0))
		}
		sort.Slice(c.Shares, func(i, j int) bool { return c.Shares[i].Bytes > c.Shares[j].Bytes })
		if c.Used > inShares {
			c.Other = c.Used - inShares
		}
		c.OtherWidth = pctStr(float64(c.Other), float64(c.Total))
		c.Dash = pctStr(float64(c.Used), float64(c.Total)) + " 100"
		switch {
		case c.Pct >= 90:
			c.Level = "bad"
		case c.Pct >= 80:
			c.Level = "warn"
		}
		d.Disks = append(d.Disks, *c)
	}

	var biggest int64
	for _, k := range kinds {
		biggest = max(biggest, k.Bytes)
	}
	for _, k := range kinds {
		kb := kindBar{KindTotal: *k, Width: pctStr(float64(k.Bytes), float64(biggest))}
		if d.Bytes > 0 {
			kb.Pct = int(k.Bytes * 100 / d.Bytes)
		}
		d.Kinds = append(d.Kinds, kb)
	}
	sort.Slice(d.Kinds, func(i, j int) bool { return d.Kinds[i].Bytes > d.Kinds[j].Bytes })
	s.renderPartial(w, "dash_storage", d)
}

// FreePct é a parte livre do disco (aparece ao passar o mouse no gráfico).
func (c diskCard) FreePct() int { return 100 - c.Pct }
