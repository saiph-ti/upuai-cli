package cmd

import (
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"github.com/upuai-cloud/cli/internal/api"
	"github.com/upuai-cloud/cli/internal/config"
	"github.com/upuai-cloud/cli/internal/skillinstall"
	"github.com/upuai-cloud/cli/internal/ui"
	"github.com/upuai-cloud/cli/internal/updatecheck"
)

var (
	flagProject     string
	flagEnvironment string
	flagOutput      string
	flagYes         bool
	flagVerbose     bool
)

var rootCmd = &cobra.Command{
	Use:   "upuai",
	Short: "Upuai Cloud CLI — Smart deploy. Brazilian infrastructure.",
	Long: `Upuai Cloud CLI

Deploy, manage, and monitor your cloud infrastructure
from the command line.

Get started:
  upuai login      Authenticate with Upuai Cloud
  upuai init       Initialize a new project
  upuai deploy     Deploy your application`,
	SilenceUsage:  true,
	SilenceErrors: true,
}

func Execute() error {
	// Resolve the active subcommand name *before* running, so an error doesn't
	// prevent us from filtering the update nudge correctly (a 'help' shown
	// after an unknown flag still returns an error from Execute()).
	executed, _, _ := rootCmd.Find(os.Args[1:])
	cmdName := topLevelCommandName(executed)

	err := rootCmd.Execute()
	if err != nil {
		ui.PrintError(err.Error())
	}

	// Update notification runs *after* the user's command — never block their
	// workflow. Errors inside MaybeNotify are silently swallowed.
	updatecheck.MaybeNotify(cmdName)

	// Ensure the Upuai agent skill exists in the linked project (backfills
	// projects that predate this feature). Idempotent, self-healing, and silent
	// unless it actually writes the file. Never blocks or errors the workflow.
	skillinstall.MaybeEnsure(cmdName)

	return err
}

// topLevelCommandName returns the name of the top-level command that owns cmd
// (`db version` → "db", `version` → "version"). The post-run skip lists in
// updatecheck/skillinstall are keyed on top-level commands; matching on the leaf
// name made any nested command called "version"/"help" silence the nudges.
func topLevelCommandName(cmd *cobra.Command) string {
	if cmd == nil {
		return ""
	}
	for cmd.HasParent() && cmd.Parent() != rootCmd {
		cmd = cmd.Parent()
	}
	return cmd.Name()
}

func init() {
	cobra.OnInitialize(config.InitGlobalConfig)

	rootCmd.PersistentFlags().StringVarP(&flagProject, "project", "p", "", "Project ID or name")
	rootCmd.PersistentFlags().StringVarP(&flagEnvironment, "environment", "e", "", "Environment (production, staging, development)")
	rootCmd.PersistentFlags().StringVarP(&flagOutput, "output", "o", "", "Output format (table, json, text)")
	rootCmd.PersistentFlags().BoolVarP(&flagYes, "yes", "y", false, "Skip confirmation prompts")
	rootCmd.PersistentFlags().BoolVarP(&flagVerbose, "verbose", "v", false, "Enable verbose output")
}

func getOutputFormat() ui.OutputFormat {
	if flagOutput != "" {
		return ui.ParseOutputFormat(flagOutput)
	}
	return ui.ParseOutputFormat(config.GetDefaultOutput())
}

func getProjectID() string {
	if flagProject != "" {
		return flagProject
	}
	cfg, _ := config.LoadProjectConfig()
	if cfg != nil {
		return cfg.ProjectID
	}
	return ""
}

func requireAuth() error {
	store := config.NewCredentialStore()
	if token := store.GetToken(); token == "" {
		return errNotAuthenticated
	}
	return nil
}

// targetProject memoiza a resolução do projeto alvo dentro do processo. Um único
// comando chega aqui mais de uma vez (`resolveServiceContext` chama
// requireProject, e o comando já pode ter chamado antes), e sem isso um
// `upuai redeploy -p api-prod -s web` fazia dois ListProjects idênticos.
var (
	targetProjectDone bool
	targetProjectID   string
	targetProjectErr  error
)

func requireProject() (string, error) {
	if !targetProjectDone {
		targetProjectDone = true
		targetProjectID, targetProjectErr = resolveTargetProject()
	}
	return targetProjectID, targetProjectErr
}

func resolveTargetProject() (string, error) {
	ref := getProjectID()
	if ref == "" {
		return "", errNoProject
	}
	// Alinha a sessão ao workspace do diretório ANTES de qualquer chamada — as
	// listagens abaixo (e o comando que chamou) só enxergam o workspace ativo.
	// Vira no-op quando -p nomeia outro projeto: aí o diretório não é o alvo.
	if err := ensureLinkedWorkspace(); err != nil {
		return "", err
	}
	// Só o flag -p pode trazer um NOME de projeto; a config linkada (.upuai/config.json)
	// já guarda o ID canônico que init/link gravaram. Resolver a config seria uma chamada
	// de rede inútil — então o fast-path devolve o ID linkado direto.
	if flagProject == "" {
		return ref, nil
	}
	return resolveProjectRef(ref)
}

// resolveProjectRef traduz o valor de -p (ID ou nome) para o ID canônico do projeto,
// listando os projetos do tenant. Espelha resolveServiceContext/resolveEnvironmentID,
// que já fazem o mesmo pra serviço/ambiente. Usado só quando -p foi passado.
func resolveProjectRef(ref string) (string, error) {
	client := api.NewClient()
	projects, err := client.ListProjects()
	if err != nil {
		return "", fmt.Errorf("resolve project %q: %w", ref, err)
	}
	resolved, err := matchProjectRef(projects, ref)
	if err != nil {
		return "", err
	}
	// Zero match devolve o ref inalterado (ver matchProjectRef). Antes de deixar
	// a API responder um 404 mudo, checa se o ref é um projeto de OUTRO workspace
	// do usuário — o único caso em que "não existe" é enganoso. Só roda no
	// caminho de erro, e só com -p: nenhum custo no fluxo normal.
	if resolved == ref && !containsProject(projects, ref) {
		if hint := crossWorkspaceHint(client, ref); hint != nil {
			return "", hint
		}
	}
	return resolved, nil
}

func containsProject(projects []api.Project, id string) bool {
	for _, p := range projects {
		if p.ID == id {
			return true
		}
	}
	return false
}

// crossWorkspaceHint devolve um erro explicando que o projeto existe, mas em
// outro workspace do usuário — ou nil quando não é esse o caso (ref é um nome
// inexistente, um ID de projeto de terceiros, ou a API está fora). Nunca
// troca de workspace: -p é ad-hoc, e mudar a sessão inteira por causa de uma
// flag deixaria o usuário em outro workspace depois do comando.
//
// O conselho só é acionável porque o preflight cede a -p (ver
// ensureLinkedWorkspace): a troca que ele pede sobrevive ao comando seguinte.
// Enquanto o pin do diretório era aplicado mesmo com -p, esta mensagem mandava
// o usuário para um ciclo — trocava, e a próxima invocação desfazia.
func crossWorkspaceHint(client *api.Client, ref string) error {
	resolved, err := client.ResolveProjectWorkspace(ref)
	if err != nil {
		return nil
	}
	target := resolved.TenantSlug
	if target == "" {
		target = resolved.TenantID
	}
	return fmt.Errorf("project %q belongs to workspace %q, not the active one — run 'upuai workspace switch %s' first",
		resolved.ProjectName, resolved.TenantName, target)
}

// matchProjectRef resolve uma referência de projeto (ID ou nome, case-insensitive)
// contra a lista do tenant. Um ID exato sempre vence. Nome de projeto NÃO é único por
// tenant (sem @unique no schema), então mais de um match por nome é reportado como
// ambíguo — listando os IDs — em vez de escolher um silenciosamente (pedido explícito
// do cliente por erro melhor). Zero match devolve o ref inalterado: um ID válido fora
// da página listada continua passando direto pra API, e um nome inexistente reproduz o
// 404 atual da API (mudança 100% aditiva, zero-regressão pra quem já usa ID).
func matchProjectRef(projects []api.Project, ref string) (string, error) {
	var byName []api.Project
	for _, p := range projects {
		if p.ID == ref {
			return p.ID, nil
		}
		if strings.EqualFold(p.Name, ref) || (p.Slug != "" && strings.EqualFold(p.Slug, ref)) {
			byName = append(byName, p)
		}
	}
	switch len(byName) {
	case 1:
		return byName[0].ID, nil
	case 0:
		return ref, nil
	default:
		var b strings.Builder
		for _, p := range byName {
			fmt.Fprintf(&b, "\n  • %s  (%s)", p.Name, p.ID)
		}
		return "", fmt.Errorf("project name %q is ambiguous (%d matches) — pass the project ID instead:%s",
			ref, len(byName), b.String())
	}
}

func requireServiceConfig() (string, string, error) {
	cfg, _ := config.LoadProjectConfig()
	if cfg == nil || cfg.ProjectID == "" {
		return "", "", errNoProject
	}
	if cfg.EnvironmentID == "" || cfg.ServiceID == "" {
		return "", "", errNoServiceConfig
	}
	// O environmentId/serviceId gravados descrevem o projeto DESTE diretório. Com
	// -p apontando outro, reusá-los faria o comando agir num alvo que ninguém
	// nomeou — e em `down`, `domain delete` e `scale` isso é destrutivo. Recusar
	// é a única resposta correta: o -p já foi validado, então agir no serviço
	// linkado seria validar um projeto e mexer em outro.
	if commandAnchor(cfg) == anchorFlag {
		return "", "", fmt.Errorf("-p %q targets a different project than this directory (%q) — "+
			"pass -s <service> to pick a service inside it, or run from that project's directory",
			flagProject, linkedProjectLabel(cfg))
	}
	// Segundo funil do preflight de workspace. `ssh`, `run`, `shell`, `ps`,
	// `config`, `scheduler` e `variables shared` operam no serviço linkado sem
	// nunca chamar requireProject() — ancorar o alinhamento só lá deixava esses
	// comandos batendo no mesmo 404 mudo que o pin existe pra evitar. É idempotente
	// (memoizado por processo), então quem passa pelos dois funis só troca uma vez.
	if err := ensureLinkedWorkspace(); err != nil {
		return "", "", err
	}
	return cfg.EnvironmentID, cfg.ServiceID, nil
}

// linkedServiceForTarget devolve o serviceId gravado no diretório quando ele
// descreve o alvo do comando, e "" quando -p nomeia outro projeto.
//
// Para os comandos em que o serviço é OPCIONAL (`deploy` sem -s deploya o
// projeto inteiro), devolver vazio é a degradação certa: some o serviço, não o
// comando. Onde o serviço é obrigatório, quem recusa é requireServiceConfig.
func linkedServiceForTarget() string {
	cfg, _ := config.LoadProjectConfig()
	if cfg == nil || commandAnchor(cfg) == anchorFlag {
		return ""
	}
	return cfg.ServiceID
}

// shouldLinkNewService diz se um serviço recém-criado deve virar o serviço
// linkado do diretório: só quando o diretório é o alvo do comando e ainda não
// tem um. Com -p nomeando outro projeto, gravar aqui repontaria este diretório
// para um serviço que não é dele.
func shouldLinkNewService(cfg *config.ProjectConfig) bool {
	return cfg != nil && cfg.ServiceID == "" && commandAnchor(cfg) == anchorDirectory
}

// linkedProjectLabel identifica o projeto do diretório para o usuário. Nome
// quando existe (é o que ele reconhece), ID como fallback — um config gravado
// por uma versão antiga pode não ter o nome.
func linkedProjectLabel(cfg *config.ProjectConfig) string {
	if cfg.ProjectName != "" {
		return cfg.ProjectName
	}
	return cfg.ProjectID
}

// resolveServiceContext returns (envID, serviceID) for the current command.
// If serviceRef is empty, the service is the linked one in .upuai/config.json
// (same guards as requireServiceConfig) and the environment is the -e one when
// given, else the linked one. If serviceRef is provided, it resolves the
// environment with resolveEnvironmentID, then matches the service by name,
// slug, or ID against the project's service list.
func resolveServiceContext(serviceRef string) (envID, serviceID string, err error) {
	if serviceRef == "" {
		envID, serviceID, err = requireServiceConfig()
		if err != nil || flagEnvironment == "" {
			return envID, serviceID, err
		}
		// -e sem -s: o serviço é o do diretório, o ambiente é o do -e. Antes o
		// ambiente gravado vencia, e `vars set K=V -e staging` gravava no linkado.
		cfg, _ := config.LoadProjectConfig()
		envID, err = resolveEnvironmentID(api.NewClient(), cfg.ProjectID)
		if err != nil {
			return "", "", err
		}
		return envID, serviceID, nil
	}

	projectID, err := requireProject()
	if err != nil {
		return "", "", err
	}

	client := api.NewClient()

	envID, err = resolveEnvironmentID(client, projectID)
	if err != nil {
		return "", "", err
	}

	services, err := client.ListServices(projectID)
	if err != nil {
		return "", "", fmt.Errorf("list services: %w", err)
	}
	svc, err := matchServiceRef(services, serviceRef)
	if err != nil {
		return "", "", err
	}
	return envID, svc.ID, nil
}

// matchServiceRef acha um serviço por ID (exato, sempre vence) ou por nome/slug
// (sem diferenciar maiúsculas). Nome repetido no projeto é AMBÍGUO e vira erro com
// os IDs — nunca o primeiro da lista: a API lista do mais novo para o mais antigo,
// e foi esse "primeiro" que levou um serviço criado só para staging à produção de
// um cliente em 15/12/2026, com dois serviços `tai-web` no mesmo projeto. A API
// recusa nome repetido desde então, mas os duplicados antigos continuam lá.
func matchServiceRef(services []api.AppService, serviceRef string) (api.AppService, error) {
	ref := strings.TrimSpace(serviceRef)
	var byName []api.AppService
	for _, s := range services {
		if s.ID == ref {
			return s, nil
		}
		if strings.EqualFold(strings.TrimSpace(s.Name), ref) || (s.Slug != "" && strings.EqualFold(s.Slug, ref)) {
			byName = append(byName, s)
		}
	}
	switch len(byName) {
	case 1:
		return byName[0], nil
	case 0:
		return api.AppService{}, fmt.Errorf("service %q not found in project — try 'upuai list' to see available services", serviceRef)
	default:
		return api.AppService{}, ambiguousServiceError(serviceRef, byName)
	}
}

func ambiguousServiceError(ref string, matches []api.AppService) error {
	var b strings.Builder
	for _, s := range matches {
		created := s.CreatedAt
		if len(created) >= 10 {
			created = created[:10]
		}
		fmt.Fprintf(&b, "\n  • %s  (%s, %s, created %s)", s.Name, s.ID, strings.ToLower(s.Type), created)
	}
	return fmt.Errorf("service name %q is ambiguous (%d services in this project have it) — pass the service ID instead (e.g. -s %s); 'upuai status' shows the environments each one runs in:%s",
		ref, len(matches), matches[0].ID, b.String())
}

// resolveEnvironmentID picks the environment ID using the same priority as the
// rest of the CLI: explicit -e flag → linked .upuai/config.json → default name
// from global config (resolved against the project's environment list).
func resolveEnvironmentID(client *api.Client, projectID string) (string, error) {
	env, err := resolveEnvironment(client, projectID)
	if err != nil {
		return "", err
	}
	return env.ID, nil
}

// resolveEnvironment resolve o ambiente-alvo (ID e nome reais) em projectID:
//
//  1. -e (ID ou nome, sem diferenciar maiúsculas) — nunca é trocado por outro;
//  2. o diretório, só quando ele é o alvo (cfg.ProjectID == projectID): o
//     ambiente gravado por ID (o nome gravado evita a rede); config antiga só
//     com o nome resolve pelo nome. O que o diretório nomeia também nunca é
//     trocado — se sumiu do projeto, é erro;
//  3. sem -e e sem o diretório como alvo: o NOME do ambiente linkado (com -p de
//     outro projeto, como sempre foi) ou o defaultEnvironment global
//     ("staging"); quando o projeto não tem esse nome e só tem UM ambiente, esse
//     ambiente. Todo projeto nasce só com production: sem isso, todo comando com
//     -p de fora de um diretório linkado exigia -e production. Com dois ou mais
//     ambientes o nome manda, e nenhum alvo que já funcionava muda.
//
// O ID do ambiente linkado só vale quando o diretório é o alvo: ambiente é
// filho de projeto, e o par cruzado era um 404 mudo na ponta.
func resolveEnvironment(client *api.Client, projectID string) (api.Environment, error) {
	cfg, _ := config.LoadProjectConfig()
	dirIsTarget := flagEnvironment == "" && cfg != nil && cfg.ProjectID == projectID
	if dirIsTarget && cfg.EnvironmentID != "" && cfg.Environment != "" {
		return api.Environment{ID: cfg.EnvironmentID, ProjectID: projectID, Name: cfg.Environment}, nil
	}

	envs, err := client.ListEnvironments(projectID)
	if err != nil {
		return api.Environment{}, fmt.Errorf("list environments: %w", err)
	}
	byRef := func(ref string) (api.Environment, bool) {
		for _, e := range envs {
			if e.ID == ref || strings.EqualFold(e.Name, ref) {
				return e, true
			}
		}
		return api.Environment{}, false
	}

	switch {
	case flagEnvironment != "":
		if e, ok := byRef(flagEnvironment); ok {
			return e, nil
		}
		return api.Environment{}, fmt.Errorf("environment %q not found in project", flagEnvironment)
	case dirIsTarget && cfg.EnvironmentID != "":
		for _, e := range envs {
			if e.ID == cfg.EnvironmentID {
				return e, nil
			}
		}
		return api.Environment{}, fmt.Errorf("the environment linked to this directory (%s) no longer exists in the project — pick one with `upuai env switch <name>` or pass -e", cfg.EnvironmentID)
	case dirIsTarget && cfg.Environment != "":
		if e, ok := byRef(cfg.Environment); ok {
			return e, nil
		}
		return api.Environment{}, fmt.Errorf("environment %q (linked to this directory) not found in project — pick one with `upuai env switch <name>` or pass -e", cfg.Environment)
	}

	name := config.GetDefaultEnvironment()
	if cfg != nil && cfg.Environment != "" {
		name = cfg.Environment
	}
	if e, ok := byRef(name); ok {
		return e, nil
	}
	if len(envs) == 1 {
		return envs[0], nil
	}
	return api.Environment{}, fmt.Errorf("environment %q not found in project — pass -e <name>", name)
}

// consumeLeadingFlag handles upuai's OWN flags that appear before the passthrough
// command in DisableFlagParsing commands (`ssh`, `run`). Because those commands turn
// off cobra flag parsing (so they don't eat flags meant for the remote/subprocess
// program, e.g. `rails console -e production`), cobra never populates the persistent
// flag globals. Without this, `upuai ssh -p adv-os -s web -- cmd` silently dropped
// -p/-e and fell back to the linked service. This recognizes the value-taking flags
// (-p/--project, -e/--environment, -o/--output, -s/--service, incl. --name=value /
// -x=value forms) and the boolean flags (-y/--yes, -v/--verbose), setting the same
// globals cobra would, so the rest of the CLI (getProjectID/resolveEnvironmentID/…)
// behaves identically to a normally-parsed command. serviceRef is threaded out via a
// pointer because it is command-local (not a persistent flag).
//
// Returns: consumed = number of args used (1 for =form/boolean, 2 for "-x value");
// matched = whether `a` was a known upuai flag; err = a value-required error.
func consumeLeadingFlag(args []string, i int, serviceRef *string) (consumed int, matched bool, err error) {
	a := args[i]
	valueFlags := []struct {
		names []string
		set   func(string)
	}{
		{[]string{"-p", "--project"}, func(v string) { flagProject = v }},
		{[]string{"-e", "--environment"}, func(v string) { flagEnvironment = v }},
		{[]string{"-o", "--output"}, func(v string) { flagOutput = v }},
		{[]string{"-s", "--service"}, func(v string) { *serviceRef = v }},
	}
	for _, vf := range valueFlags {
		for _, n := range vf.names {
			if a == n {
				if i+1 >= len(args) {
					return 0, true, fmt.Errorf("flag %s requires a value", n)
				}
				vf.set(args[i+1])
				return 2, true, nil
			}
			if strings.HasPrefix(a, n+"=") {
				vf.set(strings.TrimPrefix(a, n+"="))
				return 1, true, nil
			}
		}
	}
	boolFlags := []struct {
		names []string
		set   func()
	}{
		{[]string{"-y", "--yes"}, func() { flagYes = true }},
		{[]string{"-v", "--verbose"}, func() { flagVerbose = true }},
	}
	for _, bf := range boolFlags {
		for _, n := range bf.names {
			if a == n {
				bf.set()
				return 1, true, nil
			}
		}
	}
	return 0, false, nil
}

var (
	errNotAuthenticated = &cmdError{"not authenticated — run 'upuai login' first"}
	errNoProject        = &cmdError{"no project linked — run 'upuai init' or 'upuai link' first"}
	errNoServiceConfig  = &cmdError{"project config missing environmentId or serviceId — run 'upuai link' to reconfigure"}
)

type cmdError struct {
	msg string
}

func (e *cmdError) Error() string {
	return e.msg
}
