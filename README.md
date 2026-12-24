# Files-SMB

Servidor de arquivos **Samba (SMB3)** com painel web leve para LXC Debian 12.
Go + HTMX, binário único, sem banco de dados: o `smb.conf` e o `pdbedit` são a fonte da verdade.
Instalado, atualizado e removido pela **Central NQ**, seguindo o contrato (`Samba Linux/01-contrato-central.md`).

> O sistema se chamava QuasarFiles. Só o nome visível e o repositório mudaram: a pasta `/opt/quasarfiles`, o serviço,
> o usuário Linux e o nome do pacote continuam `quasarfiles`, para as instalações existentes atualizarem sem migração.

## O painel (Fase 1)

- **Quem entra:** o administrador criado no 1º acesso e qualquer usuário do Samba (mesmo usuário e senha das pastas de rede; o `qf-helper auth` confere a senha com o `smbclient`). Usuários do Samba marcados como administradores em Configurações → Usuários também administram; os demais só veem a Visão geral e os arquivos das pastas que acessam pela rede.
- **Visão geral:** status do Samba, protocolo mínimo, armazenamento por disco (gráfico de ocupação e barra por compartilhamento) e espaço por tipo de arquivo. Administradores também iniciam, param, reiniciam e recarregam o serviço.
- **Arquivos:** visão de todos os compartilhamentos (tamanho, quantidade, última alteração, alterados recentemente, maiores arquivos), pesquisa por nome (sem diferença de acento e maiúsculas) com filtros (num modal) por compartilhamento, pasta, arquivo/pasta, tipo, tamanho e data, árvore de pastas desde a raiz (só as pastas que a pessoa pode ver), navegação e download de arquivos ou de **pastas inteiras** (menu de três pontos → Download: um `.zip` montado durante o envio, sem ocupar disco nem memória do servidor; até 3 ao mesmo tempo; o que não puder ser lido fica de fora e é listado em `_NAO INCLUIDOS.txt`). Clicar no nome de uma coluna ordena; clicar de novo inverte. Downloads longos não são cortados pelo tempo limite: só caem se ficarem 2 minutos parados. O acesso usa `os.Root`, que não deixa sair da pasta do compartilhamento, e cada login, download, envio, movimentação, exclusão e troca de senha fica no `journalctl -u quasarfiles`. O índice de cada compartilhamento fica 60 s em cache (até 300 mil itens).
- **Enviar, mover e excluir** (aba Arquivos): só em compartilhamentos com leitura e escrita para a pessoa (vale o `read only`, `write list`, `read list` e `invalid users` do `smb.conf`, inclusive por `@grupo`).
  - *Enviar* arquivos ou uma pasta inteira e *excluir* dependem da permissão dada em Configurações → Usuários → Permissões. Administradores têm as duas; usuários comuns começam sem nenhuma. Substituir um arquivo no envio exige a de excluir.
  - *Mover* dentro do mesmo compartilhamento só depende da escrita nele. Para outro compartilhamento, exige excluir na origem e enviar no destino. Nunca substitui o que já existe; entre discos, copia primeiro e depois apaga o original.
  - Não há lixeira: a exclusão é definitiva. Pastas que contêm outro compartilhamento não podem ser movidas nem excluídas.
  - Dentro de uma pasta, dá para arrastar arquivos e pastas do computador para a tela. Na lista de todos os compartilhamentos (raiz), não. Escolher ou arrastar só monta uma lista; nada é enviado antes de *Confirmar*. A pergunta sobre o que fazer com arquivos que já existem só aparece quando há nomes iguais (nome e extensão), e a escolha vale só para esses.
  - O envio vai para um arquivo temporário (`.quasarfiles-envio-…`) e só ganha o nome final quando chega inteiro. Pastas vazias não são enviadas (o navegador não as informa).
  - O que o painel cria pertence ao usuário `quasarfiles`, com o grupo do compartilhamento e gravável por ele. A pasta precisa ser gravável pelo grupo `sambashare`.
  - Essas permissões valem só no painel: não mudam o que a pessoa faz pela pasta de rede.
- **Compartilhamentos** (administradores): criar, editar e excluir pastas, com estado da pasta (OK, inexistente, sem permissão, no disco do sistema), tamanho e quantidade de arquivos e cópia do caminho de rede.
- **Configurações → Usuários** (administradores): criar (conta Linux sem shell + Samba) já escolhendo as pastas, alterar as pastas de cada usuário, trocar a senha, tornar administrador, bloquear e remover.
- **Minha conta:** cada um troca a própria senha (as sessões abertas em outros aparelhos são encerradas). Para usuário do Samba, é a mesma senha das pastas de rede.
- **Configurações → Domínio** (administradores): nome usado no DNS da rede e opção de atender também na porta 80 (HTTP), para o painel abrir em `http://nome` sem a porta. Liga e desliga sem reiniciar; fica em `/var/lib/quasarfiles/settings.json`. A porta principal (8445) continua, porque é por ela que a Central confere o painel. O serviço tem `CAP_NET_BIND_SERVICE` só para isso.
- **Configurações → Servidor** (administradores): mostra a versão instalada, consulta no GitHub se há versão nova e atualiza pelo próprio painel (ver «Atualizar pelo painel»).
- **Animações:** entradas e efeitos curtos ao passar o mouse, feitos em CSS (só a contagem dos números usa o `app.js`). Desligam sozinhos quando o sistema da pessoa pede *reduzir movimento*.
- **Atualizar:** toda tela tem o botão Atualizar, que recalcula os dados (inclusive os tamanhos) com um indicador de carregamento. Se a conexão falhar, tenta mais duas vezes antes de avisar, e os dados anteriores continuam na tela.
- **Validar e salvar:** toda alteração é gravada num arquivo temporário e validada com `testparm -s`. Depois o `smb.conf` atual vai para `/etc/samba/backups/` (ficam os 10 mais recentes), o novo é instalado e o `smbcontrol all reload-config` é executado, sem derrubar sessões.
- **1º acesso:** a primeira tela cria o administrador do painel e depois some. Para recuperar o acesso, rode no servidor:
  `runuser -u quasarfiles -- quasarfiles set-admin -user admin`
- **Ajuda:** chamados de suporte (assunto, categoria, mensagem e anexos), com conversa, avaliação ao encerrar e um botão flutuante que mostra quantos aguardam resposta. Cada pessoa vê só os seus; administradores veem todos deste servidor. Se o suporte estiver fora, só essa tela avisa.
- **Durante uma atualização:** todas as telas abertas mostram um aviso e as alterações ficam pausadas. Listas de envio já iniciadas terminam antes de o painel reiniciar (até 10 min).
- **Ações sem volta** (excluir, remover usuário, parar o Samba, remover o painel) pedem para segurar o botão. Soltar antes cancela.
- **Erros:** a tela mostra uma frase simples e, quando há detalhe técnico, um código. O detalhe fica em `journalctl -u quasarfiles`; procure pelo código.
- `GET /api/health` (sem login) confere o Samba, o `smb.conf` e a pasta de dados: responde 200 ou 503 com `{"ok":…,"version":…,"checks":{…}}`. Use este para monitorar.
- `GET /api/v1/health` (sem login) só diz se o painel está no ar, para os scripts e a Central: `{"ok":true,"version":…,"smbd":…,"admin_configured":…,"busy":…}` (`busy` = envios em andamento).

## Pela Central NQ

| Ação | Script (no pacote) | O que faz |
|---|---|---|
| Instalar | `instalar.sh` | Instala samba/sudo/curl, cria o usuário `quasarfiles`, o helper, o sudoers e o serviço. Num Samba recém-instalado, liga SMB3 como mínimo. Porta: `--porta`, depois `NQ_PORT`, depois 8445. |
| Atualizar | `atualizar.sh` | Avisa quem está usando, espera os envios em andamento, salva a versão atual, troca, espera o `/api/v1/health` e **volta sozinho** se não subir. Não reinicia o Samba. |
| Desinstalar | `desinstalar.sh` | Sem terminal: `--simples`, que remove só o painel. `--completa` (em `uninstall_args`) ou `REMOVER_DADOS=1` apagam também os dados do painel. **O Samba, o smb.conf, os compartilhamentos e os usuários nunca são apagados.** Os arquivos só com `--apagar-arquivos` (ver «Remover»). |

### Só com o link do GitHub

```bash
git clone https://github.com/Kallebe-Assis/Files-SMB.git && cd Files-SMB
cp .env.example .env   # opcional: porta, domínio, pastas permitidas, HTTPS
bash scripts/instalar.sh
```

O instalador baixa o pacote pronto da Release do commit (se ela ainda estiver sendo gerada, espera até 5 min; se não existir, usa a última). Para atualizar: `git pull && bash scripts/atualizar.sh`. O `.env` só vale na primeira instalação; depois, edite `/etc/quasarfiles/quasarfiles.env`.

### Backup

Em Configurações → Servidor → *Fazer backup*, ou `bash /opt/quasarfiles/backup.sh [--com-arquivos] [--destino PASTA]`. Guarda o `smb.conf`, os usuários do Samba e os dados do painel e, se pedido, os arquivos compartilhados. Vai para `/var/backups/files-smb`, legível só pelo root: ele contém as senhas do Samba em forma de hash. Copie para outro lugar. A restauração é manual.

### Remover

Em Configurações → Servidor → *Remover* (só administradores): oferece um backup, pergunta o que remover, pede uma frase digitada e a senha, e por fim segurar o botão por 4 segundos. Uma das opções apaga também os arquivos das pastas compartilhadas.

Pelo terminal do servidor: `bash /opt/quasarfiles/desinstalar.sh --apagar-arquivos` oferece o backup, pede o nome do servidor e a frase `APAGAR ARQUIVOS` e espera 10 segundos. Sem terminal, recusa. Nada é apagado se houver um backup ou outro disco montado dentro de uma das pastas. Atalhos não são seguidos.

### Atualizar pelo painel

Em Configurações → Servidor aparecem a versão instalada, o que muda na nova e o registro da última atualização, por etapas. Uma janela pede a confirmação, acompanha as fases e avisa no fim: como o painel reinicia, é preciso entrar de novo.

*Atualizar agora* pede a versão mais nova ao `qf-helper update-start`. O helper roda como root e:
- monta o endereço do pacote sozinho (sempre a Release `build-<commit>` deste repositório, por HTTPS) e recusa versão igual ou mais antiga;
- roda o mesmo `/opt/quasarfiles/atualizar.sh` numa unidade própria do systemd (`quasarfiles-atualizar`), que continua enquanto o painel reinicia;
- grava a saída em `/var/log/quasarfiles/painel-atualizacao.log`, mostrada na aba.

O repositório precisa ser público e o servidor precisa de acesso à internet. A Central não fica sabendo dessa atualização: ela segue mostrando a última versão que ela mesma instalou, até o próximo *Atualizar* por lá.

O contrato é seguido em todos os scripts:
- Marcadores `::step:: ::ok:: ::info:: ::error::` quando há `NQ_ACTION` ou não há terminal.
- A verificação final também emite `::check:: ok|warn|fail|<seção>|<item>`, que alimenta a aba de verificação da Central.
- Nunca perguntam nada e usam `flock` em `/run/lock/quasarfiles.lock`.
- Log em `/var/log/quasarfiles/<ação>-<data>.log`.
- Códigos de saída: `0` ok, `1` falha (com volta automática), `2` incompatível sem nada alterado, `130/143` interrompido.

O `nq-project.json` informa à Central os scripts, o pacote (`release`, `*linux-amd64.tar.gz`), as versões por commit, `/opt/quasarfiles` e a porta 8445.

Testado num Debian 12 com systemd (Docker), simulando o lançador da Central: instalação, reinstalação, atualização, volta automática com pacote quebrado, cancelamento (143), porta incompatível (2), remoção simples e completa. Também: instalação a partir do repositório clonado, atualização com envio em andamento, backup e remoção com os arquivos.

## Versões: cada commit na main é uma versão

1. Você roda `push_github.bat` (ou faz `git push` na `main`).
2. O GitHub Actions (workflow **Pacote**) testa, compila e publica a Release `build-<sha7>` com `quasarfiles-0.1.N-linux-amd64.tar.gz`. Leva cerca de 2 minutos.
3. A Central verifica o repositório a cada 5 minutos (ou no botão *Verificar agora*) e cria uma versão para o commit.
4. *Atualizar* na Central baixa o pacote daquele commit e roda o `atualizar.sh` no servidor.

| Número | Quem define | Exemplo |
|---|---|---|
| Versão na Central | A própria Central, em sequência | `1.1.0`, `1.1.1`… |
| Versão do programa | `VERSION` (`0.1`) + quantidade de commits | `0.1.37` |
| Commit | Git | `c65e6fd` |

Os dois números de versão não coincidem. O que liga um ao outro é o **commit**: a Central passa `NQ_COMMIT`, e a verificação confere que o binário instalado é desse commit. Se não for, aparece um erro indicando a Release que deve ser conferida.

- Um commit com `[sem versao]` na mensagem **não** vira versão, nem na Central nem no painel (bom para ajustes de README). Vale o último commit do push: envie esse ajuste separado das mudanças que devem ser publicadas.
- Para mudar o começo do número do programa (ex.: `1.0`), edite o arquivo `VERSION`.

### Publicar

Na primeira vez, crie o repositório vazio no GitHub e cole o link em `REPO_URL`, dentro do `push_github.bat`. Depois disso, publicar uma versão é dar dois cliques no `push_github.bat`. Ele roda os testes, pede a mensagem do commit e envia para a `main`.

**Ainda não implementado (decisão de 2026-12-21):** o check-in de licença (§12) e o backup de configuração para a Central (§12.4.1).

## No servidor

| Caminho | Conteúdo |
|---|---|
| `/opt/quasarfiles/` | `bin/quasarfiles`, `bin/qf-helper` (root 755), scripts de manutenção e `VERSION` |
| `/etc/quasarfiles/quasarfiles.env` | porta, pastas permitidas, TLS e, se veio da Central, a chave usada para assinar os chamados (`root:quasarfiles 640`) |
| `/var/lib/quasarfiles/` | `admin.json`, `admins.json`, `permissoes.json` e a área de preparo do smb.conf (do usuário `quasarfiles`) |
| `/var/lib/quasarfiles-root/backups/` | as 3 últimas versões do programa, para a volta automática |
| `/etc/samba/backups/` | `smb.conf.original` e as cópias de cada alteração |

Comandos úteis no servidor:
- `bash /opt/quasarfiles/verificar.sh` confere tudo sem alterar nada.
- `bash /opt/quasarfiles/atualizar.sh --reverter` volta para a versão anterior.

## Segurança

- O painel roda como `quasarfiles`, sem privilégios. Tudo que precisa de root passa por **um único script**, o `qf-helper`, liberado no sudoers. Ele valida cada ação e argumento.
- A senha do admin é guardada em hash PBKDF2-SHA256 com 600 mil iterações.
- Sessão `HttpOnly` + `SameSite=Strict`, token CSRF, bloqueio de 1 min após 5 senhas erradas e CSP sem JavaScript inline.
- Compartilhamentos só podem ficar dentro de `QF_ALLOWED_ROOTS` (padrão `/mnt /srv /data`). Valores com quebra de linha são recusados, o que impede injetar seções no `smb.conf`.
- Usuários criados pelo painel entram no grupo `sambashare`. Shares novos já vêm com `force group = sambashare`.

### LXC unprivileged

Os UID/GID do container ficam deslocados em 100000 no host, então a pasta do bind mount (`mp0`) precisa ser gravável pelo grupo `sambashare` **mapeado**. Exemplo: com o GID 107 no container, rode no host:
`chgrp -R 100107 /mnt/storage && chmod -R g+rwX /mnt/storage`

## Desenvolvimento

```powershell
go test ./...
go run ./cmd/quasarfiles -demo
```

O demo abre em http://127.0.0.1:8445. Ele simula usuários, pastas e serviço usando `demo-data/smb.conf`, e o administrador é criado no 1º acesso (apague `demo-data/` para recomeçar).

Para gerar o pacote localmente (Git Bash), rode `bash scripts/build-release.sh`. O resultado sai em `release/`.

```
cmd/quasarfiles/     main: serve, version, set-admin, modo demo
internal/smbconf/    leitor/escritor do smb.conf (preserva comentários e ordem)
internal/samba/      modelo de compartilhamento + validação
internal/system/     chamadas ao helper (Real) e simulação (Fake)
internal/auth/       senha, admin do 1º acesso, sessões, limite de tentativas
internal/update/     versões publicadas no GitHub (consulta)
internal/support/    chamados de suporte na Central (assinados com a chave de licença)
internal/aviso/      erros com texto para a pessoa e causa para o registro
internal/files/      leitura, envio, movimentação e exclusão dentro dos compartilhamentos
internal/web/        rotas, templates e estáticos (htmx 2.0.4 versionado, embutidos no binário)
deploy/              helper, sudoers, unidade systemd
scripts/             instalar, atualizar, desinstalar, backup, verificar, lib, build-release
```

## Próximas fases (roteiro)

- **Fase 2:** corrigir permissões, modal "Como conectar", configurações globais (SMB3, hosts allow, bind) e restaurar backups do `smb.conf`.
- **Fase 3:** sessões ativas com "Desconectar", lixeira de rede com retenção, auditoria (`full_audit`) e visualizador de logs.
- **Central:** licença (check-in) e backup de configuração.
