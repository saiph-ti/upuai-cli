package cmd

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"
	"github.com/upuai-cloud/cli/internal/api"
	"github.com/upuai-cloud/cli/internal/envparse"
	"github.com/upuai-cloud/cli/internal/ui"
)

var (
	variablesService string
	variablesScope   string
	variablesProject bool
	variablesShared  bool
	variablesSecret  bool
)

// validEnvVarScopes mapeia o input do usuário (case-insensitive) pro valor
// canônico do enum EnvVarScope da API. Vazio = servidor mantém/aplica default.
var validEnvVarScopes = map[string]string{
	"both":    "BOTH",
	"runtime": "RUNTIME",
	"build":   "BUILD",
}

// varTarget descreve a camada-alvo das variáveis compartilhadas. Default =
// serviço; --shared = ambiente (todos os serviços do env); --project-level = global.
// Precedência na resolução do deploy: Serviço > Ambiente > Projeto.
type varTarget struct {
	layer     string // "service" | "environment" | "project"
	envID     string
	serviceID string
	projectID string
	label     string
}

// projectLayerRenamedHint explica a troca da v0.31.1: a camada de projeto era o
// bool --project, que escondia o -p/--project global (o projeto-alvo) só neste
// comando. Quem ainda escreve o bool cai aqui em vez de num erro sem contexto.
const projectLayerRenamedHint = "the project-level layer flag is now --project-level; --project/-p names the target project, as in every other command"

// withLayerRenameHint: `vars delete --project KEY` (o bool antigo) entrega KEY ao
// -p e deixa o comando sem argumento; a validação de Args falha antes de
// qualquer outra checagem, então a dica vai junto do erro dela.
func withLayerRenameHint(validate cobra.PositionalArgs) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		err := validate(cmd, args)
		if err != nil && flagProject != "" {
			return fmt.Errorf("%w — %s", err, projectLayerRenamedHint)
		}
		return err
	}
}

func resolveVarTarget() (*varTarget, error) {
	if variablesProject && variablesShared {
		return nil, fmt.Errorf("use only one of --project-level or --shared")
	}
	// `vars set --project KEY=VALUE` (o bool antigo) agora dá o KEY=VALUE ao -p.
	// Só vira dica quando o valor não é projeto nenhum: requireProject devolve o
	// ref inalterado sem match, e um projeto de nome com "=" resolve para o ID.
	if strings.Contains(flagProject, "=") {
		if pid, err := requireProject(); err == nil && pid == flagProject {
			return nil, fmt.Errorf("no project %q: %s", flagProject, projectLayerRenamedHint)
		}
	}
	switch {
	case variablesProject:
		pid, err := requireProject()
		if err != nil {
			return nil, err
		}
		return &varTarget{layer: "project", projectID: pid, label: "project (all environments)"}, nil
	case variablesShared:
		pid, err := requireProject()
		if err != nil {
			return nil, err
		}
		client := api.NewClient()
		envID, err := resolveEnvironmentID(client, pid)
		if err != nil {
			return nil, err
		}
		return &varTarget{layer: "environment", envID: envID, label: "environment (shared)"}, nil
	default:
		envID, serviceID, err := resolveServiceContext(variablesService)
		if err != nil {
			return nil, err
		}
		return &varTarget{layer: "service", envID: envID, serviceID: serviceID, label: "service"}, nil
	}
}

var variablesCmd = &cobra.Command{
	Use:     "variables",
	Aliases: []string{"vars", "variable"},
	Short:   "Manage environment variables",
	Long: `Manage environment variables in three layers (most specific wins on deploy:
service > environment > project):

  (default)        service-level — only this service
  --shared         environment-level — inherited by every service in the environment
  --project-level  project-level (global) — same value across all environments

Examples:
  upuai variables list
  upuai variables list --shared
  upuai variables set KEY=VALUE
  upuai variables set DATABASE_URL=... --shared            # shared by the env
  upuai variables set PUBLIC_ID=... --project-level        # global to the project
  upuai variables list -p my-app -s api -e production      # another project, from anywhere
  upuai variables set DATABASE_URL=... --scope runtime     # not in build
  upuai variables set NPM_TOKEN=... --scope build          # not in runtime
  upuai variables set API_KEY=... --secret                 # masked in every listing
  upuai variables delete KEY --shared

A secret's value is masked in every listing and never returned by the API, so
"upuai run" / "upuai shell" do not inject it; the running service still receives it. Setting a new value for a variable that is
already secret keeps it secret; --secret=false unmarks it.`,
}

var variablesListCmd = &cobra.Command{
	Use:   "list",
	Short: "List environment variables",
	RunE: func(cmd *cobra.Command, args []string) error {
		if err := requireAuth(); err != nil {
			return err
		}

		t, err := resolveVarTarget()
		if err != nil {
			return err
		}

		client := api.NewClient()

		var vars []api.EnvVar
		err = ui.RunWithSpinner("Loading variables...", func() error {
			var fetchErr error
			switch t.layer {
			case "project":
				vars, fetchErr = client.ListProjectVariables(t.projectID)
			case "environment":
				vars, fetchErr = client.ListEnvironmentVariables(t.envID)
			default:
				vars, fetchErr = client.ListVariables(t.envID, t.serviceID)
			}
			return fetchErr
		})
		if err != nil {
			return fmt.Errorf("failed to list variables: %w", err)
		}

		format := getOutputFormat()
		if format == ui.FormatJSON {
			ui.PrintJSON(vars)
			return nil
		}

		if len(vars) == 0 {
			ui.PrintInfo(fmt.Sprintf("No variables configured (%s)", t.label))
			return nil
		}

		fmt.Println()
		table := ui.NewTable("Key", "Value", "Secret", "Scope")
		for _, v := range vars {
			value := v.DisplayValue()
			if v.IsSecret {
				value = "********"
			}
			secret := "No"
			if v.IsSecret {
				secret = "Yes"
			}
			// GetScope: respostas legadas sem `scope` rendem BOTH (default da
			// API) — nunca uma célula vazia que pareça "sem escopo".
			table.AddRow(v.Key, value, secret, strings.ToLower(v.GetScope()))
		}
		table.Print()
		fmt.Println()

		return nil
	},
}

var variablesSetCmd = &cobra.Command{
	Use:   "set KEY=VALUE [KEY=VALUE...]",
	Short: "Set environment variables",
	Args:  withLayerRenameHint(cobra.MinimumNArgs(1)),
	RunE: func(cmd *cobra.Command, args []string) error {
		if err := requireAuth(); err != nil {
			return err
		}

		t, err := resolveVarTarget()
		if err != nil {
			return err
		}

		scope := ""
		if variablesScope != "" {
			canonical, ok := validEnvVarScopes[strings.ToLower(variablesScope)]
			if !ok {
				return fmt.Errorf("invalid --scope %q — use both|runtime|build", variablesScope)
			}
			scope = canonical
		}

		vars, err := buildVariableInputs(args, scope, secretFlag(cmd))
		if err != nil {
			return err
		}

		client := api.NewClient()

		var result []api.EnvVar
		err = ui.RunWithSpinner("Setting variables...", func() error {
			var setErr error
			switch t.layer {
			case "project":
				result, setErr = client.SetProjectVariables(t.projectID, vars)
			case "environment":
				result, setErr = client.SetEnvironmentVariables(t.envID, vars)
			default:
				result, setErr = client.SetVariables(t.envID, t.serviceID, vars)
			}
			return setErr
		})
		if err != nil {
			return fmt.Errorf("failed to set variables: %w", err)
		}

		format := getOutputFormat()
		if format == ui.FormatJSON {
			ui.PrintJSON(result)
			return nil
		}

		for _, v := range vars {
			ui.PrintSuccess(setVariableMessage(v, t.label))
		}
		printAppliesOnNextDeploy(t.layer)
		return nil
	},
}

// secretFlag devolve o --secret só quando o usuário o passou: nil = flag ausente
// (a API preserva o que a variável já é), &true marca, &false (--secret=false)
// desmarca. O tri-estado é o contrato — mandar false por default desmascararia
// todo secret cujo valor fosse trocado sem repetir a flag.
func secretFlag(cmd *cobra.Command) *bool {
	if !cmd.Flags().Changed("secret") {
		return nil
	}
	v := variablesSecret
	return &v
}

// buildVariableInputs converte os args KEY=VALUE no payload da API, aplicando o
// mesmo scope e a mesma marca de secret a todas as variáveis da chamada.
func buildVariableInputs(args []string, scope string, secret *bool) ([]api.VariableInput, error) {
	var vars []api.VariableInput
	seen := map[string]int{}
	for _, arg := range args {
		parsed, ok := envparse.ParseSingle(arg)
		if !ok {
			return nil, fmt.Errorf("invalid format %q — use KEY=VALUE", arg)
		}
		if prev, dup := seen[parsed.Key]; dup {
			return nil, fmt.Errorf("duplicate key %q (already set at arg %d)", parsed.Key, prev+1)
		}
		seen[parsed.Key] = len(vars)
		vars = append(vars, api.VariableInput{
			Key:      parsed.Key,
			Value:    parsed.Value,
			IsSecret: secret,
			Scope:    scope,
		})
	}
	return vars, nil
}

func setVariableMessage(v api.VariableInput, label string) string {
	var notes []string
	if v.IsSecret != nil {
		if *v.IsSecret {
			notes = append(notes, "secret")
		} else {
			notes = append(notes, "not secret")
		}
	}
	if v.Scope != "" && v.Scope != "BOTH" {
		notes = append(notes, "scope: "+strings.ToLower(v.Scope))
	}
	msg := "Set " + v.Key
	if len(notes) > 0 {
		msg += " (" + strings.Join(notes, ", ") + ")"
	}
	return fmt.Sprintf("%s [%s]", msg, label)
}

// printAppliesOnNextDeploy: variáveis entram no container no deploy. O processo
// que está rodando segue com os valores antigos até o próximo — a API não
// reinicia o serviço ao gravar (e, se o redeploy automático estiver ligado, o
// próximo deploy é justamente esse). Antes a camada de serviço não avisava nada.
// Em -o json não imprime: o stdout é da saída de máquina.
func printAppliesOnNextDeploy(layer string) {
	if getOutputFormat() == ui.FormatJSON {
		return
	}
	if layer == "service" {
		ui.PrintInfo(fmt.Sprintf("Takes effect on the service's next deploy — run `%s` to apply it now.", redeployHint(shellArg(variablesService))))
		return
	}
	ui.PrintInfo(fmt.Sprintf("Takes effect on the next deploy of each affected service — run `%s` on each to apply it now.", redeployHint("<service>")))
}

// redeployHint é o `upuai redeploy` que alcança o mesmo projeto, serviço e
// ambiente que o comando de variáveis alcançou: sem repetir -p/-s/-e, quem segue
// o aviso fora do serviço linkado redeploya outro serviço.
// service chega pronto para o shell (valor via shellArg, ou um placeholder).
func redeployHint(service string) string {
	hint := "upuai redeploy"
	if flagProject != "" {
		hint += " -p " + shellArg(flagProject)
	}
	if service != "" {
		hint += " -s " + service
	}
	if flagEnvironment != "" {
		hint += " -e " + shellArg(flagEnvironment)
	}
	return hint
}

// shellArg deixa um valor pronto para colar no shell: aspas simples só quando há
// caractere fora de [A-Za-z0-9._-].
func shellArg(s string) string {
	for _, r := range s {
		if !isShellSafe(r) {
			return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
		}
	}
	return s
}

func isShellSafe(r rune) bool {
	return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("._-", r)
}

var variablesDeleteCmd = &cobra.Command{
	Use:   "delete KEY",
	Short: "Delete an environment variable",
	Args:  withLayerRenameHint(cobra.ExactArgs(1)),
	RunE: func(cmd *cobra.Command, args []string) error {
		if err := requireAuth(); err != nil {
			return err
		}

		t, err := resolveVarTarget()
		if err != nil {
			return err
		}

		key := args[0]

		if !flagYes {
			confirmed, err := ui.Confirm(fmt.Sprintf("Delete variable %q (%s)?", key, t.label))
			if err != nil {
				return err
			}
			if !confirmed {
				ui.PrintInfo("Delete cancelled")
				return nil
			}
		}

		client := api.NewClient()

		err = ui.RunWithSpinner("Deleting variable...", func() error {
			switch t.layer {
			case "project":
				return client.DeleteProjectVariable(t.projectID, key)
			case "environment":
				return client.DeleteEnvironmentVariable(t.envID, key)
			default:
				return client.DeleteVariable(t.envID, t.serviceID, key)
			}
		})
		if err != nil {
			return fmt.Errorf("failed to delete variable: %w", err)
		}

		ui.PrintSuccess(fmt.Sprintf("Deleted %s", key))
		printAppliesOnNextDeploy(t.layer)
		return nil
	},
}

func init() {
	variablesCmd.PersistentFlags().StringVarP(&variablesService, "service", "s", "", "Service name, slug, or ID (overrides linked service)")
	variablesCmd.PersistentFlags().BoolVar(&variablesProject, "project-level", false, "Target project-level variables (global to all environments)")
	// `vars list --project` (o bool antigo) agora é o -p sem valor.
	variablesCmd.SetFlagErrorFunc(func(_ *cobra.Command, err error) error {
		if strings.Contains(err.Error(), "flag needs an argument: --project") {
			return fmt.Errorf("%w — %s", err, projectLayerRenamedHint)
		}
		return err
	})
	variablesCmd.PersistentFlags().BoolVar(&variablesShared, "shared", false, "Target environment-level variables (shared by all services in the environment)")
	variablesSetCmd.Flags().StringVar(&variablesScope, "scope", "", "Injection phase: both (default) | runtime (not in build) | build (not in runtime)")
	variablesSetCmd.Flags().BoolVar(&variablesSecret, "secret", false, "Mark the variables as secret (masked in listings, never returned by the API); --secret=false unmarks")
	variablesCmd.AddCommand(variablesListCmd)
	variablesCmd.AddCommand(variablesSetCmd)
	variablesCmd.AddCommand(variablesDeleteCmd)
	rootCmd.AddCommand(variablesCmd)
}
