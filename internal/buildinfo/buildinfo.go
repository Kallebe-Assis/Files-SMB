// Package buildinfo guarda a versão gravada no binário pelo scripts/build-release.sh (-ldflags -X).
package buildinfo

var (
	Version   = "dev"
	Commit    = "dev"
	BuildDate = ""
)
