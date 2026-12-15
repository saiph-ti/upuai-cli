# Padrões do CLI (Go)

## Arquitetura

```
cli/
├── main.go                    # Entry point — chama cmd.Execute()
├── Makefile                   # Build, install, test, lint, fmt
├── cmd/                       # Comandos Cobra
│   ├── root.go                # Root, flags globais, helpers (requireAuth, requireProject, requireServiceConfig, resolveServiceContext, resolveEnvironment/resolveEnvironmentID, getProjectID)
│   ├── login.go               # OAuth GitHub + Email OTP
│   ├── logout.go              # Limpa credentials
│   ├── whoami.go              # Mostra usuário, workspace, projeto — com UPUAI_TOKEN, o token (via GET /tokens/self)
│   ├── workspace.go           # `workspace` (aliases: ws, workspaces) → list, current, switch + helpers activeWorkspace/switchWorkspace/matchWorkspaceRef
│   ├── workspace_pin.go       # Preflight: alinha a sessão ao workspace do diretório linkado (decideWorkspacePin + ensureLinkedWorkspace)
│   ├── init.go                # Cria projeto (detecta framework)
│   ├── link.go                # Linka diretório a projeto existente
│   ├── unlink.go              # Deslinka diretório do projeto
│   ├── list.go                # Lista todos os projetos (alias: ls)
│   ├── open.go                # Abre projeto no browser
│   ├── delete.go              # Deleta projeto linkado
│   ├── deploy.go              # Deploy do projeto/serviço + --wait, watch mode (--watch/-w) e --image (troca a imagem de serviço de imagem no mesmo ambiente do deploy)
│   ├── up.go                  # Deploy a partir do source local (tar + upload) — NÃO é alias de deploy
│   ├── redeploy.go            # Redeploy do último deployment
│   ├── rollback.go            # Rollback de deployment
│   ├── promote.go             # Promove entre ambientes
│   ├── down.go                # Remove último deployment (para serviço)
│   ├── status.go              # Status do projeto e serviços
│   ├── add.go                 # Adiciona serviço ao projeto (wizard interativo)
│   ├── service.go             # `service delete <name>` — remove UM serviço (mantém o projeto); `service remove -s <ref> -e <env>` — tira o serviço de UM ambiente (-e obrigatório)
│   ├── process.go             # `ps` (alias: processes, process) — lista processos do serviço (web/worker/clock/release) + resolveProcess
│   ├── restart.go             # Reinicia serviço linkado (flag: --process)
│   ├── logs.go                # Visualiza logs do serviço (flags: -n/--lines, --process)
│   ├── scale.go               # Escala réplicas do serviço (N global ou web=2 worker=1 por processo)
│   ├── run.go                 # Executa comando com env vars injetadas (`-s` opcional, `--` opcional; parse manual via DisableFlagParsing)
│   ├── shell.go               # Subshell interativo com env vars do service (paridade `railway shell`)
│   ├── ssh.go                 # Sessão DENTRO do container em execução (`-s`, `--`, PTY auto, `-n` sem stdin; parse manual via DisableFlagParsing)
│   ├── db.go                  # `db connect` / `db backup` / `db restore` (despacho por engine: psql/pg_dump/pg_restore ou db_mysql.go) / `db public [status|enable|disable]` — usa endpoint público
│   ├── db_mysql.go            # MySQL: mysql/mysqldump (sabor Oracle × MariaDB), senha em option file 0600 (--defaults-file, 1º arg), espera serverTlsReady, sonda da rota, formato do dump
│   ├── db_extensions.go       # `db extensions` (ext) → list, enable, disable, update — extensões Postgres gerenciadas (allowlist da plataforma) + explainDatabaseError
│   ├── db_update.go           # `db version` (versão viva + atualização pendente) e `db update` (atualização de manutenção, --wait/--wait-timeout)
│   ├── db_credentials.go      # `db credentials` (creds) → repair, rotate — conta de aplicação do MySQL gerenciado (a senha nunca trafega pela CLI)
│   ├── configset.go           # `config show|get` e `config set` — build/deploy config do serviço (builder, comandos, health, root-dir)
│   ├── scheduler.go           # `scheduler` (cron/schedulers) → list, create (`--schedule` ou `--once`), run, pause, resume, delete
│   ├── environment.go         # Gerencia ambientes (alias: env) — subcommands: list, switch, new, delete
│   ├── variables.go           # Gerencia env vars (aliases: vars, variable) — subcommands: list, set, delete; flag `-s/--service` em todos; camada `--shared` (ambiente) / `--project-level` (projeto) — nunca um flag chamado `project`, que esconderia o `-p` global
│   ├── variables_shared.go    # `variables shared` → list/enable/disable: vínculo opt-in de shared vars (projeto/ambiente) por serviço (paridade web "Compartilhadas")
│   ├── domain.go              # Gerencia domínios custom (alias: domains) — subcommands: list, add, generate, delete
│   ├── bucket.go              # `bucket` (buckets) → `public {show,enable,disable}` — acesso anônimo de leitura
│   ├── stack.go               # `stack` (stacks) → list, get, delete — instâncias de stack deployadas
│   ├── template.go            # `template` (templates) → list, deploy <engine> — templates de database/serviço
│   ├── catalog.go             # `catalog` (templates) → list, describe, deploy <slug> — catálogo de stacks (WordPress, etc.)
│   ├── token.go               # `token` (tokens) → create, list, revoke — machine tokens escopados p/ CI (UPUAI_TOKEN)
│   ├── admin.go               # `admin storage pvcs` — dashboard de storage do cluster (exige role ADMIN)
│   ├── skill.go               # `skill` → install, status — instala/atualiza a skill de agente no projeto
│   ├── completion.go          # Gera scripts de autocompletion (bash|zsh|fish|powershell)
│   ├── upgrade.go             # Atualiza CLI para última versão
│   └── version.go             # Versão, commit, build date
├── internal/
│   ├── api/
│   │   ├── client.go          # HTTP client (doRequest, Get, Post, Put, Delete, GetRaw, token refresh automático, User-Agent)
│   │   ├── auth.go            # Endpoints de autenticação (login, OAuth, email token, /me)
│   │   ├── projects.go        # ListProjects, GetProject, CreateProject, DeleteProject, GetProjectStatus
│   │   ├── deployments.go     # Deploy, ListDeployments, GetDeployment, Rollback, Redeploy, RemoveDeployment
│   │   ├── environments.go    # ListEnvironments, CreateEnvironment, DeleteEnvironment
│   │   ├── services.go        # ListServices, CreateService
│   │   ├── instances.go       # GetInstance, UpdateInstance, SetImageSource (PATCH …/source), GetLogs, RestartInstance, ScaleInstance (process opcional)
│   │   ├── processes.go       # ListProcesses (multi-process service: web/worker/clock/release)
│   │   ├── variables.go       # ListVariables, SetVariables, DeleteVariable
│   │   ├── domains.go         # ListDomains, AddDomain, DeleteDomain
│   │   ├── database.go        # Public access (Get/SetDatabasePublicAccess; engine vazio = postgresql), extensões (List/Enable/Disable/UpdateDatabaseExtension, timeout próprio de 75s), GetDatabaseVersion, ApplyDatabaseMaintenance
│   │   ├── tokens.go          # CreateToken, ListTokens, RevokeToken, GetSelfToken (GET /tokens/self — identidade do UPUAI_TOKEN)
│   │   ├── tenant.go          # ListWorkspaces, SwitchWorkspace, ResolveProjectWorkspace (a API modela como "tenant"; o resto do CLI só fala workspace)
│   │   └── errors.go          # APIError (+ Code do catálogo) e helpers ErrorCode/StatusCode
│   ├── cabundle/
│   │   ├── cabundle.go        # Resolve o --ssl-ca dos clientes MySQL: SSL_CERT_FILE → bundle do SO → raízes Let's Encrypt embutidas (0600 em dir temporário)
│   │   └── letsencrypt-roots.pem  # ISRG Root X1/X2/YE/YR — fingerprints conferidos no CCADB; trocar exige atualizar o teste
│   ├── auth/
│   │   └── token.go           # DecodeToken — lê claims do JWT (id, roles, tenantId/tenantName). NÃO valida assinatura: só para exibir/decidir localmente
│   ├── config/
│   │   ├── global.go          # Config global (~/.upuai/config.json), Viper, env vars (UPUAI_)
│   │   ├── credentials.go     # CredentialStore (~/.upuai/credentials.json) — fonte única de auth (login interativo)
│   │   └── project.go         # ProjectConfig (.upuai/config.json), auto-gitignore, SaveProjectConfig (cria no CWD) vs UpdateProjectConfig (muta o config existente, subindo a árvore)
│   ├── detect/
│   │   ├── frameworks.go      # Lista de 11 frameworks suportados
│   │   └── detector.go        # DetectFramework, ListDetectedFrameworks
│   ├── ui/
│   │   ├── colors.go          # Paleta (Carmesim, Petroleo, VerdeMusgo, etc)
│   │   ├── styles.go          # Estilos lipgloss (Bold, Dim, Success, Error, etc)
│   │   ├── output.go          # PrintJSON, PrintKeyValue, PrintSuccess/Error/Warning/Info, PrintNotice (stderr)
│   │   ├── prompt.go          # Confirm, SelectOne, InputText, PrintBanner (usa charmbracelet/huh)
│   │   ├── spinner.go         # RunWithSpinner (usa Bubble Tea)
│   │   └── table.go           # Table com headers, rows, auto-width
│   └── watcher/
│       └── watcher.go         # File watcher com fsnotify, debounce, ignore patterns
└── pkg/
    └── version/
        └── version.go         # Version, Commit, BuildDate (injetados via ldflags)
```

## Categorias de Comandos

| Categoria | Comandos |
|-----------|----------|
| **Auth** | `login`, `logout`, `whoami`, `token` (tokens) → `create`, `list`, `revoke` |
| **Workspace** | `workspace` (ws/workspaces) → `list`, `current` (show), `switch` |
| **Projeto** | `init`, `link`, `unlink`, `list` (ls), `open`, `delete`, `status` |
| **Deploy** | `deploy`, `up` (source local — **não** é alias de deploy), `redeploy`, `rollback`, `promote`, `down` |
| **Serviço** | `add`, `service delete`, `service remove`, `ps`, `restart`, `logs`, `scale`, `run`, `shell`, `ssh` |
| **Database** | `db connect` (psql / mysql), `db backup` (pg_dump / mysqldump), `db restore` (pg_restore / mysql), `db public {status,enable,disable}`, `db extensions {enable,disable,update}`, `db version`, `db update`, `db credentials {repair,rotate}` |
| **Ambiente** | `environment` (env) → `list`, `switch`, `new`, `delete` |
| **Configuração** | `variables` (vars/variable) → `list`, `set`, `delete`, `shared {list,enable,disable}` · `domain` (domains) → `list`, `add`, `generate`, `delete` · `config` → `show` (get), `set` |
| **Agendamento** | `scheduler` (cron/schedulers) → `list`, `create`, `run`, `pause`, `resume`, `delete` |
| **Catálogo** | `catalog` → `list`, `describe`, `deploy` · `template` → `list`, `deploy` · `stack` (stacks) → `list`, `get`, `delete` |
| **Storage** | `bucket` (buckets) → `public {show,enable,disable}` |
| **Admin** | `admin storage pvcs` (exige role ADMIN) |
| **Utilitário** | `version`, `completion`, `upgrade`, `skill` → `install`, `status` |

## Adicionando Novo Comando

1. Crie `cmd/<command>.go`
2. Siga o template:

```go
package cmd

import (
    "fmt"
    "github.com/upuai-cloud/cli/internal/api"
    "github.com/upuai-cloud/cli/internal/ui"
    "github.com/spf13/cobra"
)

var myCmd = &cobra.Command{
    Use:   "my-command",
    Short: "Descrição curta",
    Long:  `Descrição longa com detalhes de uso.`,
    RunE: func(cmd *cobra.Command, args []string) error {
        // 1. Verificar auth se necessário
        if err := requireAuth(); err != nil {
            return err
        }
        // 2. Verificar projeto se necessário
        projectID, err := requireProject()
        if err != nil {
            return err
        }
        // 3. Chamar API com spinner
        client := api.NewClient()
        var result *api.SomeType
        err = ui.RunWithSpinner("Loading...", func() error {
            var apiErr error
            result, apiErr = client.SomeMethod(projectID)
            return apiErr
        })
        if err != nil {
            return fmt.Errorf("action failed: %w", err)
        }
        // 4. Output formatado
        format := getOutputFormat()
        if format == ui.FormatJSON {
            ui.PrintJSON(result)
            return nil
        }
        ui.PrintKeyValue("Key", result.Value)
        return nil
    },
}

func init() {
    myCmd.Flags().StringVar(&myFlag, "flag-name", "default", "Description")
    rootCmd.AddCommand(myCmd)
}
```

**Padrão obrigatório**:
- Use `RunE` (não `Run`) para retornar erros
- Registre o comando no `init()` com `rootCmd.AddCommand()`
- Use `requireAuth()` e `requireProject()` do `root.go`
- Use `requireServiceConfig()` para comandos que operam em um serviço específico (logs, restart, scale, variables, domain, run)
- Use `getOutputFormat()` e `resolveEnvironment(client, projectID)` do `root.go` (ambiente com ID e nome reais; nunca o nome cru de `-e`/config/default)
- Para **mutar** o `.upuai/config.json` de um projeto já linkado, use `config.UpdateProjectConfig(func(c *config.ProjectConfig){...})` — nunca `LoadProjectConfig` + `SaveProjectConfig`. `SaveProjectConfig` grava relativo ao CWD e, rodado de um subdiretório, cria um config sombra que esconde o do root. `SaveProjectConfig` é só para `init`/`link`, que declaram o diretório como raiz do projeto.

## Padrão de Subcomandos

Para comandos com subcomandos (como `variables`, `domain`, `environment`):

```go
package cmd

import "github.com/spf13/cobra"

// Comando pai — sem RunE próprio
var parentCmd = &cobra.Command{
    Use:     "parent",
    Aliases: []string{"p"},
    Short:   "Manage resources",
}

// Subcomando list
var parentListCmd = &cobra.Command{
    Use:   "list",
    Short: "List resources",
    RunE: func(cmd *cobra.Command, args []string) error {
        // implementação...
        return nil
    },
}

// Subcomando add
var parentAddCmd = &cobra.Command{
    Use:   "add <name>",
    Short: "Add a resource",
    Args:  cobra.ExactArgs(1),
    RunE: func(cmd *cobra.Command, args []string) error {
        // implementação...
        return nil
    },
}

func init() {
    parentCmd.AddCommand(parentListCmd)
    parentCmd.AddCommand(parentAddCmd)
    rootCmd.AddCommand(parentCmd)
}
```

**Convenção**: subcomandos são registrados no comando pai via `parentCmd.AddCommand()`, e o pai é registrado no root.

## Helpers do root.go

| Helper | Retorno | Descrição |
|--------|---------|-----------|
| `requireAuth()` | `error` | Verifica se há credenciais válidas |
| `requireProject()` | `(string, error)` | Retorna projectID (flag `-p` resolvido ou config), erro se não linkado. **Também roda `ensureLinkedWorkspace()`**. Memoizado por processo |
| `requireServiceConfig()` | `(string, string, error)` | Retorna `(environmentID, serviceID)` do diretório, erro se não configurado. **Também roda `ensureLinkedWorkspace()`** — comandos de serviço (`ssh`, `run`, `shell`, `ps`, `config`, `scheduler`, `variables shared`) sem `-s` nunca passam por `requireProject()`. **Recusa quando `-p` nomeia outro projeto**: o serviço gravado é deste diretório |
| `resolveServiceContext(serviceRef)` | `(envID, serviceID, error)` | Se `serviceRef` vazio, o serviço é o do diretório (`requireServiceConfig`) e o ambiente é o do `-e` quando dado (senão o linkado); senão resolve via `ListServices` + `matchServiceRef` usando `resolveEnvironmentID` |
| `matchServiceRef(services, ref)` | `(api.AppService, error)` | ID exato vence; nome/slug sem diferenciar maiúsculas; **nome repetido no projeto é erro de ambíguo com os IDs**, nunca o primeiro da lista (a API lista do mais novo ao mais antigo — incidente `tai-web`, 15/12/2026). Todo lugar que resolve serviço por nome passa por aqui |
| `resolveEnvironment(client, projectID)` | `(api.Environment, error)` | Ambiente-alvo na ordem: flag `-e` (ID ou nome, sem diferenciar maiúsculas) → o do diretório, só quando ele é o alvo (por ID, zero rede com o nome gravado; config antiga por nome) → com `-p` de outro projeto, o NOME linkado como preferência (como na 0.30.0), senão `defaultEnvironment`. Só esse último degrau cai no **único** ambiente quando o projeto não tem o nome e só tem um (todo projeto nasce só com `production`); o que `-e` ou o diretório-alvo nomeia nunca é trocado (sumiu = erro). Comandos que mandam o NOME à API (`deploy`, `up`, `status`) usam o `Name` daqui, para o nome e o ID nunca divergirem |
| `resolveEnvironmentID(client, projectID)` | `(envID, error)` | `resolveEnvironment(...).ID` |
| `getProjectID()` | `string` | Retorna project ID (flag > config > vazio) |
| `getOutputFormat()` | `string` | Retorna formato (table \| json \| text) |

**Padrão `-s/--service`**: TODO comando que opera num service aceita `-s <name|slug|id>` para target ad-hoc, paridade com `railway -s <svc>`. Implementação: chamar `resolveServiceContext(flagValue)` — nunca `requireProject()` + `requireServiceConfig()` em sequência, que resolvia o `-p` e depois o descartava, agindo no serviço do diretório. Comandos que mudam estado (`deploy`, `up`, `redeploy`, `rollback`, `restart`, `scale`, `down`, `domain`, `config set`) foram os últimos a ganhar a flag e eram justamente os que mais doíam com o alvo errado.

### Workspace (helpers em `cmd/workspace.go` / `cmd/workspace_pin.go`)

| Helper | Retorno | Descrição |
|--------|---------|-----------|
| `activeWorkspace()` | `(*auth.TokenClaims, error)` | Workspace ativo lido do claim do JWT guardado (zero rede). `(nil, nil)` sem sessão de usuário **ou com machine token** — um `UPUAI_TOKEN` é opaco e seu workspace não é legível no cliente |
| `activeWorkspacePin()` | `(id, name string)` | Par pra gravar no `.upuai/config.json` (vazio quando não há claim) |
| `decideTargetAnchor(ref, linkedID, linkedName)` | `targetAnchor` | Puro, zero rede: `anchorDirectory` sem `-p` ou com `-p` nomeando o próprio projeto linkado; `anchorFlag` caso contrário |
| `commandAnchor(cfg)` | `targetAnchor` | `decideTargetAnchor` aplicado ao diretório atual |
| `ensureLinkedWorkspace()` | `error` | Preflight: alinha a sessão ao workspace do diretório. Memoizado por processo. **No-op quando o anchor é `anchorFlag`** |
| `linkedServiceForTarget()` | `string` | `serviceId` do diretório, ou `""` quando `-p` nomeia outro projeto (para comandos onde o serviço é opcional, ex. `deploy`) |
| `shouldLinkNewService(cfg)` | `bool` | Se um serviço recém-criado deve virar o linkado do diretório |
| `switchWorkspace(client, id)` | `error` | Troca + persiste o novo par de tokens. Barra machine token |
| `adoptWorkspaceForProject(...)` | `(bool, error)` | Adota o workspace dono de um projeto após 403/404 — usado por `upuai link <id>` |

**Workspace é implícito, nunca um parâmetro de comando**: a sessão é escopada a UM workspace (claim `tenantId`) e a API 404 tudo que está fora dele. O alinhamento vem do **pin do diretório** (`workspaceId` no `.upuai/config.json`), aplicado por `ensureLinkedWorkspace()` nos **dois** funis de contexto — `requireProject()` e `requireServiceConfig()`. Ancorar em só um deixa metade dos comandos descoberta (há teste de arquitetura travando o invariante: `TestWorkspacePreflightCoversBothContextFunnels`).

**O alinhamento segue o ALVO, não o diretório** (`targetAnchor`). Sem `-p`, ou com `-p` nomeando o próprio projeto linkado, o alvo é o diretório e o pin manda. Com `-p` nomeando outro projeto, o diretório deixa de ser o alvo: o pin não move a sessão, e o `environmentId`/`serviceId` gravados não são reusados. Compor as duas regras não é opcional — enquanto o pin era aplicado mesmo com `-p`, o CLI sugeria `upuai workspace switch <ws>` e desfazia a troca na invocação seguinte, um ciclo insatisfazível de dentro de qualquer diretório linkado (`TestPreflightConsultsTheAnchor`, `TestEnsureLinkedWorkspaceYieldsToProjectFlag`).

Corolário: contexto derivado do diretório só vale quando o diretório É o alvo. `requireServiceConfig()` recusa em vez de agir no serviço errado, `resolveEnvironmentID()` ignora o env linkado de outro projeto, e comandos onde o serviço é opcional usam `linkedServiceForTarget()`. Nunca leia `cfg.EnvironmentID`/`cfg.ServiceID` direto num comando — passe por esses helpers.

Não adicione flag `--workspace` por comando: cada troca rotaciona os tokens da sessão inteira, então um override ad-hoc deixaria o usuário em outro workspace depois que o comando terminasse. A única exceção é `upuai link <id>`, onde adotar o workspace do argumento **é** o significado do comando (declarar o pin do diretório).

## API Client

### Uso

```go
client := api.NewClient()            // Usa credenciais salvas
```

### Métodos HTTP

```go
client.Get(path, &result)              // GET com JSON unmarshal
client.GetRaw(path) ([]byte, error)    // GET sem unmarshal (raw bytes, para logs/texto)
client.Post(path, body, &result)
client.Put(path, body, &result)
client.Delete(path)
client.DeleteJSON(path, &result)       // DELETE cujo corpo de resposta interessa
```

`GetRaw` é usado quando a API retorna texto plano (ex: logs). Retorna `[]byte` em vez de fazer JSON unmarshal.

### Token refresh automático

O `doRequest` intercepta respostas 401 e tenta refresh via `/auth/refresh`. Se o refresh funcionar, a request original é repetida automaticamente.

### Error handling

```go
err := client.Get("/path", &result)

// Ramifique pelo CÓDIGO estável do catálogo (apps/api/src/lib/error-codes.ts),
// nunca pela mensagem — ela é texto de UI, traduzível e reescrito sem aviso.
// Os helpers atravessam wraps de fmt.Errorf("%w").
switch api.ErrorCode(err) {
case "NOT_A_MEMBER":
    // orientação específica
}
if api.StatusCode(err) == 404 { /* ... */ }
```

## Configuração — 3 Camadas

| Camada | Arquivo | Escopo |
|--------|---------|--------|
| Global | `~/.upuai/config.json` | Viper, defaults (apiUrl, environment, output) |
| Credenciais | `~/.upuai/credentials.json` | Token, refresh token, user info |
| Projeto | `.upuai/config.json` | projectId, projectName, **workspaceId, workspaceName**, environment, framework, environmentId, serviceId |

**Prioridade**: env var (`UPUAI_*`) > flag CLI > config projeto > config global > default

O `workspaceId` é o **pin do diretório**: `init`/`link` gravam o workspace ativo, e `ensureLinkedWorkspace()` realinha a sessão quando você entra no diretório com outro workspace ativo. Configs anteriores ao campo são curados sob demanda via `GET /tenant/resolve` — ausência é estado válido, nunca erro.

## UI — Componentes Disponíveis

### Output

```go
ui.PrintSuccess("Done!")           // ✓ Done!
ui.PrintError("Failed")            // ✗ Failed (para stderr)
ui.PrintWarning("Careful")         // ! Careful
ui.PrintInfo("Note")               // ℹ Note
ui.PrintKeyValue("Key", "val", "Key2", "val2")  // Pares alinhados
ui.PrintJSON(anyStruct)            // JSON indentado para stdout
ui.PrintBanner()                   // "Upuai Cloud" com tagline
```

### Interação

```go
value, err := ui.InputText("Title", "placeholder")
selected, err := ui.SelectOne("Choose:", []string{"a", "b"})
confirmed, err := ui.Confirm("Are you sure?")
```

### Spinner

```go
err := ui.RunWithSpinner("Loading...", func() error {
    // operação longa
    return nil
})
```

### Table

```go
table := ui.NewTable("Name", "Status", "URL")
table.AddRow("api", "running", "https://...")
table.Print()
```

### Output formats

```go
format := getOutputFormat()  // table | json | text
if format == ui.FormatJSON {
    ui.PrintJSON(data)
    return nil
}
```

### Cores e estilos (lipgloss)

- `ui.Carmesim`, `ui.Petroleo`, `ui.VerdeMusgo` — cores primárias
- `ui.Success`, `ui.Error`, `ui.Warning`, `ui.Info` — estilos de status
- `ui.Accent`, `ui.Muted`, `ui.Bold`, `ui.Dim` — estilos gerais
- `ui.StatusRunning`, `ui.StatusStopped`, `ui.StatusBuilding` — status de serviço

## Detecção de Frameworks

Para adicionar um novo framework, adicione ao slice `Frameworks` em `internal/detect/frameworks.go`:

```go
{
    Name:      "NuxtJS",
    Files:     []string{"nuxt.config.ts", "nuxt.config.js"},
    BuildCmd:  "npm run build",
    StartCmd:  "npm start",
    OutputDir: ".nuxt",
}
```

**Campos**: `Name`, `Files` (qualquer match = detectado), `BuildCmd`, `StartCmd`, `OutputDir` (opcional)

## File Watcher (`deploy --watch`)

- Usa fsnotify com debounce de 500ms
- Ignora: `.git`, `node_modules`, `.next`, `dist`, `build`, `.upuai`, `__pycache__`, `.venv`, `vendor`, `bin`
- Monitora recursivamente o diretório do projeto

## Convenções

### Nomenclatura
- **Arquivos**: kebab-case (`my-command.go`)
- **Pacotes**: snake_case ou single word (`config`, `detect`)
- **Funções públicas**: PascalCase (`NewClient`)
- **Funções privadas**: camelCase (`doRequest`)
- **Constantes**: camelCase para internas, PascalCase para exportadas

### Error handling
- Use `fmt.Errorf("context: %w", err)` para wrap
- Retorne errors do `RunE`, não faça `os.Exit` nos comandos
- Use `ui.PrintError()` apenas no root (já feito no `Execute()`)
- Para checar status code da API, type-assert para `*api.APIError`

### Flags
- Flags locais no `init()` do arquivo do comando
- Flags globais no `root.go`
- Use `--flag-name` (kebab-case)
- Variáveis de flag: `flagCamelCase` ou `commandFlagName`

### Confirmações
- Use `ui.Confirm()` antes de ações destrutivas (rollback, promote, delete, down)
- Respeite `--yes` (`flagYes`) para skip em CI

## Anti-Patterns

- **NÃO** use `fmt.Println` para erros — use `ui.PrintError` ou retorne error
- **NÃO** crie clients API em `init()` — crie dentro do `RunE`
- **NÃO** faça `os.Exit()` em comandos — retorne error para o root tratar
- **NÃO** acesse credenciais diretamente — use `config.NewCredentialStore()`
- **NÃO** ignore o output format — sempre cheque `getOutputFormat()` e suporte JSON
- **NÃO** hardcode URLs — use `config.GetAPIURL()`
- **NÃO** esqueça de registrar o comando no `init()` com `rootCmd.AddCommand()`

## Checklist para Novas Features

- [ ] Comando criado em `cmd/<name>.go` com `RunE`
- [ ] Registrado no `init()` com `rootCmd.AddCommand()`
- [ ] `requireAuth()` chamado se precisa de autenticação
- [ ] `requireProject()` chamado se precisa de projeto linkado
- [ ] `requireServiceConfig()` chamado se precisa de serviço (logs, restart, scale, etc)
- [ ] Spinner (`ui.RunWithSpinner`) para operações de API
- [ ] Suporte a `--output json` (`getOutputFormat()`)
- [ ] Confirmação (`ui.Confirm`) antes de ações destrutivas
- [ ] `--yes` respeitado para skip de confirmação
- [ ] Errors wrapped com contexto (`fmt.Errorf("ctx: %w", err)`)
- [ ] Endpoint adicionado em `internal/api/` (tipo + método no Client)
- [ ] Se subcomandos: registrar via `parentCmd.AddCommand()` + pai em `rootCmd.AddCommand()`

## Clientes de banco externos (`db connect|backup|restore`)

- O engine vem de `PublicAccessInfo.Engine` (`postgresql` | `mysql`; vazio = API antiga = Postgres). O caminho Postgres é o histórico e tem teste de argv travado (`TestPostgresToolsArgvUnchanged`) — não mude sem querer.
- **Senha nunca em argv nem em env.** MySQL: option file 0600 num `os.MkdirTemp` (0700) via `runMySQLWithSecrets`, passado como `--defaults-file` no PRIMEIRO argumento (o cliente exige; `--defaults-extra-file` deixaria o `~/.my.cnf` sobrescrever a senha), removido ao fim do processo — também em erro e sinal. `os.Exit` pula defers: devolva o exit code e saia depois da limpeza.
- **Antes de publicar o banco**, resolva o que pode recusar: cliente local ausente, `--out` ausente (Postgres), dump do engine errado (`fetchPublicAccess` → checagens → `ensureEnabled`).
- MySQL anterior ao endpoint público reinicia uma vez ao ligar (`serverTlsReady=false`): exige `--yes` ou confirmação e espera o certificado (`waitForServerTLS`).
- Testes nunca discam host real: `mysqlRouteProbe` é injetado em `resetDBFlags`; clientes falsos via PATH (`db_mysql_unix_test.go`) ou o próprio binário de teste (`TestMySQLHelperProcess`).
