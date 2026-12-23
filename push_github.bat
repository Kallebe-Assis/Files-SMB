@echo off
setlocal EnableExtensions
chcp 65001 >nul
rem ==========================================================================
rem  Files-SMB - envia o codigo para o GitHub (branch main)
rem
rem  Cada push na main gera uma versao nova: o GitHub Actions (workflow
rem  "Pacote") compila e publica a Release build-<commit>, e a Central NQ
rem  passa a oferecer essa versao (0.1.N, N = quantidade de commits).
rem
rem  Uso: de dois cliques, ou no terminal:
rem       push_github.bat "mensagem do commit"
rem ==========================================================================

rem >>> COLE AQUI O LINK DO REPOSITORIO (ex.: https://github.com/Kallebe-Assis/Files-SMB.git)
set "REPO_URL=https://github.com/Kallebe-Assis/Files-SMB.git"

cd /d "%~dp0"

if "%REPO_URL%"=="COLE_AQUI_O_LINK_DO_REPOSITORIO" (
  echo [erro] Edite este arquivo e preencha REPO_URL com o link do repositorio.
  goto :fim_erro
)

where git >nul 2>&1 || (echo [erro] Git nao encontrado. Instale o Git for Windows. & goto :fim_erro)

if not exist "internal\web\static\htmx.min.js" (
  echo [erro] Falta internal\web\static\htmx.min.js - o pacote nao compila sem ele.
  goto :fim_erro
)

rem --- repositorio local ---
if not exist ".git" (
  echo == Criando o repositorio local
  git init -b main || goto :fim_erro
)

rem --- remoto origin ---
git remote get-url origin >nul 2>&1
if errorlevel 1 (
  git remote add origin "%REPO_URL%" || goto :fim_erro
) else (
  git remote set-url origin "%REPO_URL%" || goto :fim_erro
)
echo == Remoto: %REPO_URL%

rem --- testes antes de enviar (se o Go estiver instalado) ---
where go >nul 2>&1
if not errorlevel 1 (
  echo == Rodando os testes
  go vet ./... || (echo [erro] go vet falhou: corrija antes de enviar. & goto :fim_erro)
  go test ./... || (echo [erro] Testes falharam: corrija antes de enviar. & goto :fim_erro)
)

rem --- commit ---
set "MSG=%~1"
if "%MSG%"=="" set /p "MSG=Mensagem do commit (Enter = Atualizacao do Files-SMB): "
if "%MSG%"=="" set "MSG=Atualizacao do Files-SMB"

git add -A || goto :fim_erro
git diff --cached --quiet
if errorlevel 1 (
  echo == Arquivos no commit:
  rem --no-pager: sem isso, listas longas abrem o paginador e param em (END) antes do commit
  git --no-pager diff --cached --stat
  git commit -m "%MSG%" || goto :fim_erro
) else (
  echo == Nada novo para commitar; enviando o que ja existe.
)

rem --- push ---
git branch -M main
echo == Enviando para o GitHub
git push -u origin main || goto :fim_erro

for /f %%c in ('git rev-list --count HEAD') do set "N=%%c"
for /f %%s in ('git rev-parse --short HEAD') do set "SHA=%%s"
set /p VBASE=<VERSION
echo.
echo [ ok ] Enviado. Versao esperada: %VBASE%.%N%  (commit %SHA%)
echo        Acompanhe em: GitHub ^> Actions ^> Pacote. Em ~2 min a Release build-%SHA% aparece
echo        e a Central NQ passa a oferecer a atualizacao.
goto :fim

:fim_erro
echo.
echo Nada foi enviado.
pause
exit /b 1

:fim
pause
exit /b 0
