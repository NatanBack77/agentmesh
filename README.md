# agentmesh

Motor local, standalone, para rodar vários agentes de terminal (`claude`,
`codex`, `gemini`, `opencode`, ou shells comuns) lado a lado e fazê-los se
comunicar: mandar mensagem, delegar tarefa e esperar o resultado, rodar
comando num shell e ler a saída de volta.

Extraído do motor de orquestração do [Openfield](https://github.com/NatanBack77/Openfield)
(o app de canvas para agentes), removendo tudo que é específico de GUI
(Wails, canvas, kanban, notas, workspaces) — sobrou só o núcleo de
comunicação entre agentes, para rodar puro no terminal.

## Como funciona

Um único processo (`agentmesh serve`) spawna cada agente **dentro da sua
própria sessão [tmux](https://github.com/tmux/tmux)** — é o tmux quem faz a
emulação de terminal de verdade (tamanho, scroll, redraw), não uma PTY
gerenciada à mão. O motor só lê a tela renderizada (`tmux capture-pane`)
pra detectar quando o agente termina o turno (regex sobre o texto — funciona
com qualquer CLI, sem precisar que o agente coopere) e expõe uma API HTTP
local (loopback, `127.0.0.1`) com as primitivas de comunicação. Todo agente
registrado é peer de todos os outros — não existe passo de "desenhar uma
seta" como no Openfield: é uma malha (mesh) plana.

**Requer `tmux` instalado** (`sudo apt install tmux` / `dnf` / `brew`) —
único pré-requisito de sistema além do binário do `agentmesh`.

## Windows (sem tmux e sem pseudo-terminal)

No Windows o agentmesh não usa tmux nem ConPTY. Ele faz o que o OpenBot faz com
o Claude: roda o agente **headless, por pipes** (`stdin`/`stdout`), com
`claude -p --input-format stream-json --output-format stream-json --verbose`.
Cada mensagem vira uma linha JSON no `stdin`; o fim do turno é o evento
`result` no `stdout` — detecção exata, sem regex sobre a tela. Encerrar um
agente derruba a árvore inteira com `taskkill /T /F`.

```powershell
go build -o agentmesh.exe ./cmd/agentmesh
agentmesh spawn coder claude      # o motor sobe sozinho, em background
agentmesh attach coder            # no próprio terminal: texto + Enter = mensagem
agentmesh send coder "olhe o PR"
```

- `attach`/`watch` acompanham a transcrição pelo terminal (cmd, PowerShell ou
  Windows Terminal). Dentro do `attach`: `/interrupt` interrompe o turno,
  `/detach` (ou Ctrl+C) sai.
- Requer o Claude Code já logado (ou `ANTHROPIC_API_KEY`). Instalação nativa
  (`claude.exe`) ou via npm; o shim `claude.cmd` do npm é resolvido para o
  `cli.js` real, igual ao OpenBot, para não passar pelo `cmd.exe`.
- Só o Claude tem integração completa. Outros comandos (shell, codex...) rodam
  "crus" por pipes: programa que exige TTY de verdade não funciona assim, e o
  fim do turno deles é inferido pela tela. `usage --tmux` vira `usage --watch`.
- `AGENTMESH_BACKEND=pipe` testa esse backend no Linux/macOS;
  `AGENTMESH_BACKEND=tmux` força o tmux.

## Instalar numa máquina nova

Pré-requisitos: [Go](https://go.dev/dl/) 1.21+ (`go version` pra conferir)
e `tmux` (`tmux -V`). Este repositório é privado — quem for instalar
precisa ter acesso a ele (te peça pra adicionar como colaborador, ou use um
token/chave SSH sua já autorizada).

```bash
git clone git@github.com:NatanBack77/agentmesh.git
cd agentmesh
./scripts/install.sh
```

O script compila e coloca o binário em `~/.local/bin/agentmesh`. Se
`~/.local/bin` não estiver no `PATH`, ele avisa e mostra a linha pra
adicionar no `~/.bashrc`/`~/.zshrc`. Sem acesso à internet pra clonar mas
com o binário já compilado em outra máquina Linux/amd64 equivalente, basta
copiar o arquivo `~/.local/bin/agentmesh` — é um binário estático, sem
instalador (só precisa do `tmux` já instalado no destino).

Depois de instalado, confirme:

```bash
agentmesh --help
```

### Deixar o motor sempre rodando (opcional)

Qualquer comando (`agentmesh spawn`, `agentmesh ls`, ...) já sobe o motor
sozinho em background se não encontrar um rodando — não precisa fazer nada
manual. Se preferir controlar isso à parte (por exemplo, pra ele sobreviver
mesmo sem nenhum terminal aberto), existe uma unidade systemd de usuário
pronta em `scripts/agentmesh.service`:

```bash
mkdir -p ~/.config/systemd/user
cp scripts/agentmesh.service ~/.config/systemd/user/
systemctl --user daemon-reload
systemctl --user enable --now agentmesh

# opcional: sobreviver a reboot mesmo sem login gráfico/SSH ativo
loginctl enable-linger "$USER"

# conferir
systemctl --user status agentmesh
journalctl --user -u agentmesh -f
```

## Teste automático (um comando só)

```bash
agentmesh demo
```

Sobe o motor sozinho se ele não estiver rodando, spawna duas sessões
`claude` de verdade em diretórios isolados, passa pelas telas de boot
(tema/confiança) sem você apertar nada, espera as duas ficarem prontas,
manda uma instruir a outra a chamar `agentmesh send` sozinha (via a
ferramenta Bash dela — comunicação real entre agentes, não simulada), e
confirma que a mensagem chegou na tela da segunda. No fim deixa as duas
rodando pra você explorar (`agentmesh attach alpha`) ou `agentmesh kill`
pra encerrar. Use `--agent codex` (ou outro provider) pra testar com outra
CLI no lugar de `claude`.

Nota: a detecção de "o agente terminou o turno" é feita por regex sobre a
tela (não existe API oficial pra isso em nenhum desses CLIs) — às vezes ela
acerta cedo ou tarde demais, e telas de diálogo (tema, confiança) podem se
parecer com um prompt pronto. O motor já reconhece e ignora os diálogos
conhecidos do Claude Code; se ainda assim travar num CLI diferente, rode
`agentmesh attach NOME` pra ver a tela com os próprios olhos e destravar na
mão (é um `tmux attach` de verdade — funciona igual a entrar em qualquer
sessão tmux).

## Uso

```bash
# 1. spawna os agentes (o motor sobe sozinho se não estiver rodando)
cd ~/meu-projeto                # sem --cwd, usa o diretório atual
agentmesh spawn coder    claude
agentmesh spawn reviewer claude

# 2. lista quem está rodando
agentmesh ls

# 3. entra interativamente num agente — é um tmux attach de verdade
agentmesh attach coder          # Ctrl+B D desanexa sem matar o processo

# 4. de outro terminal, ou de dentro de um dos agentes via Bash tool:
agentmesh send reviewer "dá uma olhada no PR aberto"        # não bloqueia
agentmesh handoff coder "implementa X" --timeout 300        # bloqueia e traz o resultado
agentmesh exec meushell "npm test"                           # só em agentes shell

agentmesh whoami                # identidade do agente atual
agentmesh dashboard             # mostra a URL do painel web local
agentmesh watch reviewer        # acompanha, somente leitura (tmux attach -r)
agentmesh kill reviewer
```

## Dashboard local

Com o motor rodando (ou depois de qualquer comando que o suba em
background), rode:

```bash
agentmesh dashboard
```

Ele imprime a URL `http://127.0.0.1:8990/dashboard`. O painel recebe
atualizações em tempo real por SSE (`/dashboard/events`) e tem 4 abas:

- **Visão geral** — saúde do mesh, lista de agentes e o mapa de
  delegação (grafo real, não lista plana — a posição de cada nó vem da
  árvore parent_id/chain_depth).
- **Agentes** — a mesma lista, com busca e filtro por status. Clicar num
  agente abre um drawer com "Ver tela ao vivo": a tela real do tmux
  atualizando sozinha (SSE, `GET /agents/{id}/screen/events`), mais um
  campo pra digitar e enviar um comando/mensagem direto pro agente sem
  sair do navegador. Custo zero de captura extra — o mesmo poll de 300ms
  que já existe pra detecção de status (`OutputMonitor`) alimenta esse
  stream; ele só empurra pro navegador quando o texto muda de verdade.
- **Coordenação** — a topologia de delegação em tamanho grande, mais os
  sinais/primitivas do mesh.
- **Custos** — quota real do plano (barras de sessão/semana, os
  MESMOS números de claude.ai → Configurações → Uso e do `/status` do
  Codex), custo em `$` por provider/modelo nas últimas 24h/7 dias, e
  custo por diretório de trabalho (a aproximação mais precisa de "custo
  por tarefa" que dá pra medir sem cada CLI ter uma tag de tarefa
  explícita — cada um já grava o `--cwd` exato de cada turno).
  Detalhado logo abaixo em "Quanto eu tô gastando?".

O botão **+ Novo agente** do dashboard tem um seletor de pasta pro
`--cwd`: autocomplete com diretórios já conhecidos (agentes ativos,
allowlist, projetos com uso recente de IA) e um botão 📁 que abre um
navegador de pastas dentro do próprio painel — clica pra entrar/subir de
diretório e confirma, sem digitar o caminho na mão. Não é o explorador
nativo do SO (nenhuma página web recebe o caminho real de um
`showDirectoryPicker()` do navegador — é sandboxing de privacidade
deliberado); é uma lista de diretórios servida por `GET /fs/browse`, que
roda como o mesmo usuário local que já tem acesso ao disco todo — mesmo
resultado prático (navegar e escolher em vez de digitar), sem depender
do navegador expor algo que ele nunca expõe.

Dois agentes podem apontar pro **mesmo** diretório sem problema (é só
repetir o `--cwd`, ou rodar os dois `spawn` da mesma pasta).

Quando o agente spawnado é `claude`, o `agentmesh` já injeta via
`--append-system-prompt` a instrução de que ele pode usar a CLI `agentmesh`
(disponível no PATH, com `AGENTMESH_TERMINAL_ID`/`AGENTMESH_URL` já no
ambiente) através da ferramenta Bash para falar com os outros agentes —
então um `claude` pode chamar `agentmesh peers` / `agentmesh send` /
`agentmesh handoff` sozinho, sem intervenção sua. Para qualquer provider
(inclusive shells puros), o motor também escreve `.agentmesh/peers.md` no
diretório de trabalho de cada agente — uma lista simples de quem mais está
rodando, legível por qualquer ferramenta de leitura de arquivo.

## Qualquer modelo de IA, não só os quatro citados acima

`claude`/`codex`/`gemini`/`opencode` só ganham detecção de turno afinada
(regex específico pro jeito que cada um desenha o prompt). Qualquer OUTRO
comando funciona igual, sem lista de permissão nenhuma — `agentmesh spawn
nome qualquer-cli-no-path` cai num padrão genérico de prompt (`$`/`>`/`❯`).
Se você tiver um CLI de IA diferente instalado, já dá pra usar hoje.

## Primitivas

- **`send`** — entrega a mensagem agora (se o agente estiver ocioso) ou
  enfileira (se estiver processando); não bloqueia quem chamou.
- **`broadcast`** — igual ao `send`, mas manda pra TODOS os outros agentes
  registrados de uma vez.
- **`handoff`** — entrega a mensagem, espera o agente terminar o turno, e
  devolve o que ele produziu. Bloqueante, com timeout configurável e
  detecção de deadlock/ciclo na cadeia de delegação.
- **`exec`** — igual a `handoff`, mas só aceita alvos que sejam shells
  puros (`bash`/`zsh`/`sh`/`fish`) — é a forma seguro de um agente rodar um
  comando "no terminal visível do usuário" sem escrever na entrada de
  outro agente.

## `--role`: dar uma persona ao agente já no spawn

```bash
agentmesh spawn revisor claude --role "Você revisa código em busca de bugs de segurança. Nunca escreva código novo, só aponte problemas."
```

O texto é entregue como a primeira mensagem do agente, assim que ele sai
das telas de boot — funciona pra qualquer provider (não só claude).

## Isolamento por git worktree

Duas (ou mais) sessões trabalhando no MESMO repositório ao mesmo tempo,
sem pisar no trabalho não commitado uma da outra:

```bash
agentmesh spawn coder claude --cwd ~/meu-repo --worktree
agentmesh spawn fixer claude --cwd ~/meu-repo --branch bugfix/login
```

Cada agente ganha seu próprio `git worktree` (checkout físico separado,
mesmo `.git` compartilhado — barato, não é um clone) numa branch própria.
Sem `--branch`, o nome vira `agentmesh/<nome-do-agente>`; com `--branch`,
`--worktree` fica implícito. Reusar o mesmo `--branch` num spawn seguinte
faz o checkout da branch existente (continua de onde parou) em vez de dar
erro. Os worktrees ficam em `<repo>/.agentmesh/worktrees/` — vale a pena
adicionar `.agentmesh/` ao `.gitignore` do repo.

`agentmesh ls` mostra a branch de cada agente isolado numa coluna própria.

**Ao encerrar, por padrão NADA é apagado** — `agentmesh kill` só mata a
sessão tmux; o worktree e a branch continuam lá pra você revisar/mergear
na mão:

```bash
agentmesh kill coder                                   # mantém tudo
agentmesh kill coder --remove-worktree                 # remove o worktree (recusa se tiver mudança não commitada)
agentmesh kill coder --remove-worktree --force          # remove mesmo com mudança não commitada
agentmesh kill coder --remove-worktree --delete-branch --force  # remove worktree E apaga a branch
```

## Diagnóstico: "⚠ precisa de atenção"

`agentmesh ls` marca com `⚠` qualquer agente cuja tela bata com um diálogo
bloqueante conhecido do Claude Code (confiança de pasta, menu de permissão)
— sinal de que ninguém confirmou aquilo ainda. `agentmesh attach NOME`
resolve na hora. (Hoje só reconhece os diálogos do Claude Code; outros
providers ainda não têm esse padrão mapeado.)

## Variáveis de ambiente

- `AGENTMESH_URL` — onde falar com o motor (default `http://127.0.0.1:8990`).
- `AGENTMESH_TERMINAL_ID` — identidade de quem está chamando a CLI; setada
  automaticamente nos agentes que o próprio `agentmesh spawn` cria.

## Quanto eu tô gastando?

Três formas de ver, e duas métricas genuinamente diferentes por trás
delas — vale entender a diferença antes de confiar em qualquer uma:

- **quota real da assinatura** — % de sessão(5h)/semana já usada, os
  MESMOS números da tela de conta do provider. Só existe pra quem
  logou via OAuth (Pro/Max no Claude, ChatGPT no Codex); API key pura
  não tem quota de assinatura pra reportar. É a métrica que aparece na
  barrinha do rodapé e na aba **Custos** do dashboard.
- **custo equivalente em `$`** — quanto o uso registrado localmente
  custaria se fosse cobrado por token no preço de lista da API (por
  isso `~$`, com til de propósito). Não é o que você paga de fato numa
  assinatura fechada — é só uma régua pra comparar dia com dia. É a
  métrica do `agentmesh usage` (recibo no terminal) e da tabela de
  custo por modelo na aba **Custos** do dashboard.

Os dois números não precisam bater, e normalmente não batem: numa
assinatura, o `~$` costuma parecer bem maior que o que você paga de
fato — é exatamente a diferença entre pagar por token e pagar um
plano fechado.

**`agentmesh usage`** dá o extrato completo, formatado como um recibo:

```
∴╌∴╌∴╌∴╌∴╌∴╌∴╌∴╌∴╌∴╌∴╌∴╌∴╌∴╌∴╌∴╌∴╌∴╌∴╌∴╌∴╌∴╌∴╌∴╌∴╌∴╌∴╌∴╌∴╌∴╌∴╌
         A G E N T M E S H   recibo de uso · claude
∴╌∴╌∴╌∴╌∴╌∴╌∴╌∴╌∴╌∴╌∴╌∴╌∴╌∴╌∴╌∴╌∴╌∴╌∴╌∴╌∴╌∴╌∴╌∴╌∴╌∴╌∴╌∴╌∴╌∴╌∴╌

  HOJE                                                  ~$2.03
  3.7M tokens   █▇▁ 4% de 50/dia

  7 DIAS                                              ~$383.83
  1099.6M tokens   █▇▁ 128% de 300/sem  ▲ estourou

················· POR DIA ····································
  2026-08-23 ........................................  ~$200.42  595.8M tok
  2026-08-24 ........................................  ~$181.39  500.0M tok
  2026-08-25 ..........................................  ~$2.03  3.7M tok
```

```bash
agentmesh usage             # hoje + últimos 7 dias, por dia e por modelo
agentmesh usage --days 30   # janela maior
```

Sem gráfico traffic-light de verde/amarelo/vermelho pra tudo — só fica
vermelho quando o orçamento realmente estourou. O resto é o número, o
sparkline da tendência dos últimos dias e o extrato por dia/modelo.

**`agentmesh usage --tmux`** dá pro recibo uma sessão tmux só dele —
sobe (ou reconecta a) uma sessão `agentmesh-usage` que fica se
redesenhando sozinha e te joga dentro dela, igual `agentmesh attach`
faz com um agente. `Ctrl+B D` desanexa sem matar nada: ela continua
rodando em background, e o próximo `agentmesh usage --tmux` — desse
terminal ou de qualquer outro — só reconecta em vez de duplicar.

```bash
agentmesh usage --tmux                       # entra na sessão, cria se não existir
agentmesh usage --watch                      # o mesmo recibo se redesenhando, sem tmux (Ctrl+C sai)
agentmesh usage --watch --interval 30        # troca o intervalo de atualização (default 15s)
```

A sessão `agentmesh-usage` sobe com a status bar do tmux **desligada**
de propósito — o pane inteiro já é o recibo completo, então repetir os
mesmos valores em miniatura no rodapé seria só duplicar informação.
Isso é diferente da barrinha compacta abaixo, que existe justamente
pra ficar visível *junto* de outra coisa (o terminal de um agente).

**No rodapé de todo agente `claude` que você spawna** já vem uma versão
compacta, atualizada sozinha a cada 20s pelo tmux — não precisa abrir
nada separado, é só `agentmesh attach nome` e olhar embaixo:
`⏱ sessão ███░░░░░░░ 33% 2h31  ·  📆 semana █░░░░░░░░░ 14% seg 17:00`
(azul <60%, âmbar 60–85%, vermelho ≥85% — não verde: o tema padrão do
tmux já usa fundo verde, e uma barra verde some nele).

Essa barrinha usa a **quota real da sua assinatura** — os mesmos
números de claude.ai → Configurações → Uso (sessão de 5h, semana),
lidos do mesmo endpoint que aquela tela chama, com o token OAuth que
o próprio `claude` já salva em `~/.claude/.credentials.json` (nenhum
login novo, nenhuma credencial do agentmesh). Não fixa plano nenhum
no código — só repassa a % que a Anthropic já calculou pra sua conta:

- **Pro / Max 5x / Max 20x** (testado ao vivo numa conta Pro): mostra
  normal, sessão e semana sempre preenchidas.
- **Team / Enterprise**: deve funcionar pros mesmos dois campos; a
  resposta desses planos costuma trazer campos extras (limite por
  membro, orçamento da org) que o agentmesh ignora de propósito — não
  testado ao vivo contra um desses ainda.
- **Free, ou API key pura sem login `claude.ai`**: sem
  `claudeAiOauth` no credentials → cai pro custo estimado em `$`
  (abaixo). API key avulsa não tem quota de assinatura pra reportar.

**`agentmesh usage` (o recibo completo) e o extrato por dia/modelo**
usam uma métrica diferente: os transcripts que o **Claude Code já
grava sozinho** em `~/.claude/projects/**/*.jsonl`, convertidos pro
preço de lista da API — é **custo equivalente** (`~$`), não a quota
da assinatura, e os dois números não precisam bater. Não precisa do
motor rodando, e cobre TODO uso de Claude Code na máquina, não só os
agentes que o agentmesh spawnou.

Orçamento padrão: $50/dia e $300/semana. Pra ajustar ao seu plano real:

```bash
export AGENTMESH_DAILY_BUDGET=100     # $ que você considera "cheio" no dia
export AGENTMESH_WEEKLY_BUDGET=500
```

(A primeira leitura demora alguns segundos — varre todos os transcripts.
Fica em cache por 60s, então nem o extrato nem a barra do rodapé travam
esperando.)

**codex também tem quota real agora** — sem nem precisar de rede: o
Codex CLI já grava, em todo turno, dentro do próprio rollout
(`~/.codex/sessions/**/*.jsonl`), o mesmo par sessão(5h)/semana que ele
usa pra montar o `/status` (`primary`/`secondary`, com `resets_at` e
`plan_type`) — o agentmesh só lê a última entrada da sessão mais
recente. Testado ao vivo contra uma conta Plus antes de shipar.

**gemini/opencode ainda não têm quota** — o Gemini CLI não grava
histórico de sessão/uso localmente nesta máquina (nem estava instalado
pra eu confirmar se grava em algum outro lugar), e o opencode não expõe
um conceito de "% da janela de rate limit" — ele já calcula um custo em
`$` por mensagem (visível na tabela do dashboard), mas isso é preço de
lista, não quota de assinatura.

## Custo de recursos

Desprezível. Cada sessão tmux usa poucos MB de RAM e CPU irrelevante — o
que consome recursos de verdade é o processo do agente (`claude`/`codex`/
etc.) rodando dentro, exatamente igual a se você tivesse aberto ele à mão
num terminal comum. tmux não duplica processo nem adiciona nada pesado.

## O que ficou de fora (de propósito)

Isto é só o núcleo de comunicação. Não tem: canvas visual, kanban, notas,
roles/personas, spawn recursivo por agente, workspaces múltiplos, MCP
server. Tudo isso existe no [Openfield](https://github.com/NatanBack77/Openfield)
completo, que usa este mesmo desenho de motor por trás de uma GUI.
