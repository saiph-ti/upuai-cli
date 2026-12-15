package cmd

import (
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/cobra"
	"github.com/upuai-cloud/cli/internal/api"
	"github.com/upuai-cloud/cli/internal/config"
	"github.com/upuai-cloud/cli/internal/git"
	"github.com/upuai-cloud/cli/internal/ui"
)

// serviceTypeLabels are the user-facing names shown in the interactive picker.
// serviceTypeAPIValues are the corresponding API values (must match API enum).
var serviceTypeLabels = []string{"app", "bucket", "database", "docker", "docker image", "function", "github", "gitlab"}
var serviceTypeAPIValues = map[string]string{
	"app":          "empty",
	"bucket":       "bucket",
	"database":     "database",
	"docker":       "docker",
	"docker image": "docker_image",
	"function":     "function",
	"github":       "github",
	"gitlab":       "gitlab",
}

// normalizeServiceType accepts both the picker label ("docker image") and the
// API value ("docker_image", the spelling the docs and the API enum use), in
// any case and with `_`/`-` as separators. Only the label used to be accepted,
// so `--type docker_image` — copied straight from the docs — was refused.
func normalizeServiceType(raw string) (string, bool) {
	key := strings.ToLower(strings.TrimSpace(raw))
	key = strings.NewReplacer("_", " ", "-", " ").Replace(key)
	key = strings.Join(strings.Fields(key), " ")
	value, ok := serviceTypeAPIValues[key]
	return value, ok
}

// defaultBucketRegion mirrors the value the web UI sends today
// (apps/web/.../bucket-picker-dialog.tsx). MinIO behind the orchestrator
// is single-region; this is a label, not a routing knob.
const defaultBucketRegion = "us-east-1"

var (
	flagAddType               string
	flagAddWorker             bool
	flagAddName               string
	flagAddEngine             string
	flagAddImage              string
	flagAddRepo               string
	flagAddBranch             string
	flagAddRootDir            string
	flagAddBuilder            string
	flagAddDockerfilePath     string
	flagAddDockerContext      string
	flagAddStartCommand       string
	flagAddHealthCheck        string
	flagAddHealthCheckTimeout int
	flagAddShutdownTimeout    int
	flagAddRegistryUser       string
	flagAddRegistryPassword   string
	flagAddRegistryHost       string
)

var addCmd = &cobra.Command{
	Use:   "add",
	Short: "Add a new service to the project",
	Long: `Add a new service to the project via interactive wizard.

Examples:
  upuai add
  upuai add --type database --name postgres
  upuai add --type github --name api --repo org/repo --branch main
  upuai add --name worker --repo org/repo --worker --start-command "bundle exec sidekiq"
  upuai add --type github --name api --repo https://github.com/org/monorepo --root-dir apps/api --builder dockerfile --docker-context ../..`,
	RunE: func(cmd *cobra.Command, args []string) error {
		if err := requireAuth(); err != nil {
			return err
		}

		projectID, err := requireProject()
		if err != nil {
			return err
		}

		client := api.NewClient()

		// Ambiente vem do PROJETO alvo, nunca do environmentId cru do diretório:
		// com -p nomeando outro projeto, aquele ID pertence a outra árvore e o
		// serviço nasceria no ambiente errado. resolveEnvironmentID já aplica a
		// precedência certa (-e → env linkado do mesmo projeto → default).
		envID, err := resolveEnvironmentID(client, projectID)
		if err != nil {
			return err
		}
		cfg, _ := config.LoadProjectConfig()

		// Select service type (skip picker if --image or --repo implies the type)
		serviceTypeLabel := flagAddType
		if serviceTypeLabel == "" && flagAddImage == "" && flagAddRepo == "" {
			serviceTypeLabel, err = ui.SelectOne("Service type:", serviceTypeLabels)
			if err != nil {
				return err
			}
		}
		serviceType := "empty"
		if serviceTypeLabel != "" {
			var ok bool
			serviceType, ok = normalizeServiceType(serviceTypeLabel)
			if !ok {
				return fmt.Errorf(
					"invalid service type %q\n  valid types: %v (docker_image also accepted)\n  if you expected %q to work, run 'upuai upgrade' — it was added in v0.4.0\n  docs: https://upuai.com.br/docs/upuai-cli",
					serviceTypeLabel, serviceTypeLabels, serviceTypeLabel,
				)
			}
		}

		// Managed database/cache (Postgres, Redis, MySQL, Mongo) provisiona via
		// template gerenciado — cria o serviço + injeta as connection vars
		// (DATABASE_URL/REDIS_URL/...) automaticamente. O caminho genérico
		// CreateService(type=database) criava um nó "vazio" sem provisionamento
		// nem variáveis, o que confundia (relato de integração Rails). Mesmo
		// padrão do bucket acima: tipo com provisionamento dedicado.
		if serviceType == "database" {
			return runManagedDatabaseAdd(projectID, envID, cfg, flagAddName, flagAddEngine)
		}

		// Enter service name
		name := flagAddName
		if name == "" {
			name, err = ui.InputText("Service name:", "my-service")
			if err != nil {
				return err
			}
		}

		if name == "" {
			return fmt.Errorf("service name is required")
		}

		// Bucket has its own provisioning endpoint that creates the underlying
		// MinIO bucket + credentials in addition to the canvas service node.
		// Source/builder/start-command flags are not meaningful here.
		if serviceType == "bucket" {
			var bucketResp *api.CreateBucketAsServiceResponse
			err = ui.RunWithSpinner("Creating bucket...", func() error {
				var createErr error
				bucketResp, createErr = client.CreateBucketAsService(projectID, &api.CreateBucketAsServiceRequest{
					Name:          name,
					Region:        defaultBucketRegion,
					EnvironmentID: envID,
				})
				return createErr
			})
			if err != nil {
				if taken := serviceNameTaken(err); taken != nil {
					return taken
				}
				return fmt.Errorf("failed to create bucket: %w", err)
			}

			format := getOutputFormat()
			if format == ui.FormatJSON {
				ui.PrintJSON(bucketResp)
				return nil
			}

			fmt.Println()
			ui.PrintSuccess(fmt.Sprintf("Bucket %s created", bucketResp.Name))
			ui.PrintKeyValue(
				"Service ID", bucketResp.ServiceID,
				"Bucket ID", bucketResp.BucketID,
				"Name", bucketResp.Name,
				"Region", bucketResp.Region,
			)

			if shouldLinkNewService(cfg) {
				_ = config.UpdateProjectConfig(func(c *config.ProjectConfig) {
					c.ServiceID = bucketResp.ServiceID
					c.ServiceName = bucketResp.Name
				})
				fmt.Println()
				ui.PrintInfo("Linked to new bucket")
			}

			fmt.Println()
			return nil
		}

		// Resolve source and override type if --image or --repo provided.
		// --repo is normalized to "owner/repo" before sending — the API rejects
		// URLs and the UI dialog assumes that exact format. See runbook
		// 2026-05-08-cli-source-normalization.md.
		var source *api.ServiceSourceConfig
		if flagAddImage != "" {
			serviceType = "docker_image"
			source = &api.ServiceSourceConfig{Image: flagAddImage}
			// Credencial de registry privado é opcional, mas se vier a password,
			// o user também precisa (paridade com o magic env-var da plataforma).
			if (flagAddRegistryUser != "") != (flagAddRegistryPassword != "") {
				return fmt.Errorf("--registry-user e --registry-password devem ser usados juntos")
			}
		} else if flagAddRepo != "" {
			repo, detected, parseErr := git.ParseRepoWithProvider(flagAddRepo)
			if parseErr != nil {
				return fmt.Errorf("--repo: %w", parseErr)
			}
			// --type, quando dado, precisa ser github|gitlab pra combinar com --repo.
			explicit := ""
			if flagAddType != "" {
				if serviceType != "github" && serviceType != "gitlab" {
					return fmt.Errorf("--type %s não combina com --repo (use --type github|gitlab ou omita)", flagAddType)
				}
				explicit = serviceType
			}
			provider, resolveErr := git.ResolveProvider(explicit, detected)
			if resolveErr != nil {
				return fmt.Errorf("--repo: %w", resolveErr)
			}
			serviceType = provider
			branch := flagAddBranch
			if branch == "" {
				branch = "main"
			}
			source = &api.ServiceSourceConfig{
				Repo:          repo,
				Branch:        branch,
				RootDirectory: git.NormalizeRootDir(flagAddRootDir),
			}
		} else if flagAddRootDir != "" {
			source = &api.ServiceSourceConfig{RootDirectory: git.NormalizeRootDir(flagAddRootDir)}
		}

		// --worker: background sem HTTP/domínio. Ortogonal ao type (source). Exige
		// um source de código (github/gitlab/docker) — não faz sentido em db/bucket.
		workloadKind := ""
		if flagAddWorker {
			switch serviceType {
			case "github", "gitlab", "docker", "docker_image":
				workloadKind = "worker"
			default:
				return fmt.Errorf("--worker requires a code source: use --repo (github/gitlab) or --image (docker)")
			}
		}

		var service *api.AppService
		err = ui.RunWithSpinner("Creating service...", func() error {
			var createErr error
			service, createErr = client.CreateService(projectID, &api.CreateServiceRequest{
				Name:          name,
				Type:          serviceType,
				WorkloadKind:  workloadKind,
				EnvironmentID: envID,
				Source:        source,
			})
			return createErr
		})
		if err != nil {
			if taken := serviceNameTaken(err); taken != nil {
				return taken
			}
			return fmt.Errorf("failed to create service: %w", err)
		}

		// Credencial de registry privado (imagem privada): grava as env vars
		// mágicas que a plataforma consome (DOCKER_REGISTRY_*) e marca a senha
		// como secret. A API as converte em imagePullSecret e as remove do
		// runtime do container (não vazam). Paridade Railway.
		if flagAddImage != "" && flagAddRegistryUser != "" && flagAddRegistryPassword != "" {
			secret := true
			vars := []api.VariableInput{
				{Key: "DOCKER_REGISTRY_USERNAME", Value: flagAddRegistryUser},
				{Key: "DOCKER_REGISTRY_PASSWORD", Value: flagAddRegistryPassword, IsSecret: &secret},
			}
			if flagAddRegistryHost != "" {
				vars = append(vars, api.VariableInput{Key: "DOCKER_REGISTRY_HOST", Value: flagAddRegistryHost})
			}
			err = ui.RunWithSpinner("Setting registry credentials...", func() error {
				_, setErr := client.SetVariables(envID, service.ID, vars)
				return setErr
			})
			if err != nil {
				ui.PrintWarning(fmt.Sprintf("Service created but registry credentials failed: %v", err))
			}
		}

		// Apply build/deploy config if any flags were provided
		hasBuildConfig := flagAddBuilder != "" || flagAddDockerfilePath != "" || flagAddDockerContext != ""
		if flagAddShutdownTimeout < 0 || flagAddShutdownTimeout > maxShutdownTimeoutSeconds {
			return fmt.Errorf("--shutdown-timeout must be between 1 and %d seconds", maxShutdownTimeoutSeconds)
		}
		hasDeployConfig := flagAddStartCommand != "" || flagAddHealthCheck != "" || flagAddHealthCheckTimeout > 0 || flagAddShutdownTimeout > 0
		if hasBuildConfig || hasDeployConfig {
			req := &api.UpdateInstanceRequest{}
			if hasBuildConfig {
				req.Build = &api.InstanceBuildConfig{
					Builder:        flagAddBuilder,
					DockerfilePath: flagAddDockerfilePath,
					DockerContext:  flagAddDockerContext,
				}
			}
			if hasDeployConfig {
				req.Deploy = &api.InstanceDeployConfig{
					StartCommand:    flagAddStartCommand,
					HealthCheckPath: flagAddHealthCheck,
				}
				// Serviço nascendo agora: não existe valor anterior para
				// resetar, então só enviamos o timeout quando ele foi pedido.
				if flagAddHealthCheckTimeout > 0 {
					req.Deploy.HealthCheckTimeout = &flagAddHealthCheckTimeout
				}
				if flagAddShutdownTimeout > 0 {
					req.Deploy.ShutdownTimeoutSeconds = api.OptionalIntValue(flagAddShutdownTimeout)
				}
			}
			err = ui.RunWithSpinner("Configuring service...", func() error {
				return client.UpdateInstance(envID, service.ID, req)
			})
			if err != nil {
				ui.PrintWarning(fmt.Sprintf("Service created but config update failed: %v", err))
			}
		}

		format := getOutputFormat()
		if format == ui.FormatJSON {
			ui.PrintJSON(service)
			return nil
		}

		fmt.Println()
		ui.PrintSuccess(fmt.Sprintf("Service %s created", service.Name))
		ui.PrintKeyValue(
			"ID", service.ID,
			"Name", service.Name,
			"Type", service.Type,
		)

		// Update local config if no service was linked
		if shouldLinkNewService(cfg) {
			_ = config.UpdateProjectConfig(func(c *config.ProjectConfig) {
				c.ServiceID = service.ID
				c.ServiceName = service.Name
			})
			fmt.Println()
			ui.PrintInfo("Linked to new service")
		}

		fmt.Println()
		return nil
	},
}

// runManagedDatabaseAdd provisiona um banco/cache gerenciado via template
// (Postgres, Redis, MySQL, Mongo). Espelha o fluxo do bucket: o template cria
// o ServiceInstance + injeta as connection vars (DATABASE_URL/REDIS_URL/...) no
// momento da criação. Seleção do engine: flag --engine (match por engine ou
// nome) ou picker interativo. Sem nome → o template usa o default
// "<engine>-<versão>".
func runManagedDatabaseAdd(projectID, envID string, cfg *config.ProjectConfig, name, engine string) error {
	client := api.NewClient()

	var templates []api.DatabaseTemplate
	err := ui.RunWithSpinner("Loading managed database templates...", func() error {
		var listErr error
		templates, listErr = client.ListTemplates()
		return listErr
	})
	if err != nil {
		return fmt.Errorf("failed to list templates: %w", err)
	}
	if len(templates) == 0 {
		return fmt.Errorf("no managed database templates available")
	}

	chosen, err := pickDatabaseTemplate(templates, engine)
	if err != nil {
		return err
	}

	req := &api.DeployTemplateRequest{
		TemplateID:    chosen.ID,
		Name:          name,
		EnvironmentID: envID,
	}
	var resp *api.DeployTemplateResponse
	err = ui.RunWithSpinner(fmt.Sprintf("Provisioning managed %s...", chosen.Engine), func() error {
		var deployErr error
		resp, deployErr = client.DeployTemplate(projectID, req)
		return deployErr
	})
	if err != nil {
		if taken := serviceNameTaken(err); taken != nil {
			return taken
		}
		return fmt.Errorf("failed to provision %s: %w", chosen.Engine, err)
	}

	format := getOutputFormat()
	if format == ui.FormatJSON {
		ui.PrintJSON(resp)
		return nil
	}

	fmt.Println()
	ui.PrintSuccess(fmt.Sprintf("Managed %s %s provisioned", chosen.Engine, chosen.Version))
	for _, s := range resp.Services {
		ui.PrintKeyValue("Service ID", s.ID, "Name", s.Name)
	}
	ui.PrintInfo("Connection variables (DATABASE_URL/REDIS_URL/...) are injected automatically — reference them from your app service.")

	// Liga o config local ao primeiro serviço criado se nada estava linkado.
	if shouldLinkNewService(cfg) && len(resp.Services) > 0 {
		_ = config.UpdateProjectConfig(func(c *config.ProjectConfig) {
			c.ServiceID = resp.Services[0].ID
			c.ServiceName = resp.Services[0].Name
		})
		fmt.Println()
		ui.PrintInfo("Linked to new managed database")
	}

	fmt.Println()
	return nil
}

// managedEngineAliases traduz os nomes curtos anunciados no help (--engine
// postgres|mongo) para o engine canônico do catálogo de templates
// (postgresql/mongodb). Sem isso o match exato contra engine/nome do template
// recusava exatamente o que o próprio help ensina a digitar.
var managedEngineAliases = map[string]string{
	"postgres": "postgresql",
	"mongo":    "mongodb",
}

// canonicalEngine normaliza o engine digitado (trim + lower + alias).
func canonicalEngine(engine string) string {
	e := strings.ToLower(strings.TrimSpace(engine))
	if canonical, ok := managedEngineAliases[e]; ok {
		return canonical
	}
	return e
}

// templateMatchesEngine: o template casa pelo engine canônico ou pelo nome
// exibido (ex: "PostgreSQL"), case-insensitive.
func templateMatchesEngine(t api.DatabaseTemplate, engine string) bool {
	canonical := canonicalEngine(engine)
	return strings.EqualFold(t.Engine, canonical) ||
		strings.EqualFold(t.Name, canonical) ||
		strings.EqualFold(t.Name, strings.TrimSpace(engine))
}

// pickDatabaseTemplate resolve o template escolhido: por --engine (match em
// engine ou nome, case-insensitive, aceitando os aliases curtos) ou via picker
// interativo quando o flag é vazio.
func pickDatabaseTemplate(templates []api.DatabaseTemplate, engine string) (*api.DatabaseTemplate, error) {
	if engine != "" {
		for i := range templates {
			if templateMatchesEngine(templates[i], engine) {
				return &templates[i], nil
			}
		}
		available := make([]string, len(templates))
		for i, t := range templates {
			available[i] = t.Engine
		}
		return nil, fmt.Errorf("no managed database template matches engine %q (available: %s)", engine, strings.Join(available, ", "))
	}

	labels := make([]string, len(templates))
	for i, t := range templates {
		labels[i] = fmt.Sprintf("%s %s", t.Name, t.Version)
	}
	selected, err := ui.SelectOne("Database engine:", labels)
	if err != nil {
		return nil, err
	}
	for i := range labels {
		if labels[i] == selected {
			return &templates[i], nil
		}
	}
	return nil, fmt.Errorf("invalid selection")
}

func init() {
	addCmd.Flags().StringVar(&flagAddType, "type", "", "Service type: app, bucket, database, docker, docker_image, function, github, gitlab")
	addCmd.Flags().BoolVar(&flagAddWorker, "worker", false, "Create a background worker (no HTTP/domain) — combine with --repo or --image")
	addCmd.Flags().StringVar(&flagAddName, "name", "", "Service name (skips prompt)")
	addCmd.Flags().StringVar(&flagAddEngine, "engine", "", "Managed database engine (postgres, redis, mysql, mongo) — used with --type database to skip the picker")
	addCmd.Flags().StringVar(&flagAddImage, "image", "", "Docker image to deploy (e.g. nginx:latest) — sets type to docker_image")
	addCmd.Flags().StringVar(&flagAddRepo, "repo", "", "Git repo as 'owner/repo' ou URL (github.com/gitlab.com) — o tipo é detectado pelo host; --type força github|gitlab")
	addCmd.Flags().StringVar(&flagAddBranch, "branch", "main", "Git branch (used with --repo, default: main)")
	addCmd.Flags().StringVar(&flagAddRootDir, "root-dir", "", "Root directory within the repo (for monorepos, e.g. apps/api; . builds from the repo root)")
	addCmd.Flags().StringVar(&flagAddBuilder, "builder", "", "Build system: dockerfile or railpack")
	addCmd.Flags().StringVar(&flagAddDockerfilePath, "dockerfile-path", "", "Path to Dockerfile, relative to the root directory (used with --builder dockerfile)")
	addCmd.Flags().StringVar(&flagAddDockerContext, "docker-context", "", "Dockerfile build context, relative to the root directory (e.g. ../.. for the repository root)")
	addCmd.Flags().StringVar(&flagAddStartCommand, "start-command", "", "Command to start the service")
	addCmd.Flags().StringVar(&flagAddHealthCheck, "health-check", "", "HTTP path for health check (e.g. /health)")
	addCmd.Flags().IntVar(&flagAddHealthCheckTimeout, "health-check-timeout", 0, "Seconds the app may take to answer the health check before the deploy fails (default 300, max 600)")
	addCmd.Flags().IntVar(&flagAddShutdownTimeout, "shutdown-timeout", 0, "Seconds between SIGTERM and SIGKILL of each replica when the version leaves (default 30, max 300)")
	addCmd.Flags().StringVar(&flagAddRegistryUser, "registry-user", "", "Usuário do registry privado (com --image, imagem privada)")
	addCmd.Flags().StringVar(&flagAddRegistryPassword, "registry-password", "", "Senha/token do registry privado (armazenada como secret)")
	addCmd.Flags().StringVar(&flagAddRegistryHost, "registry-host", "", "Host do registry (ex: ghcr.io); inferido da imagem se omitido")
	rootCmd.AddCommand(addCmd)
}

// serviceNameTaken devolve a recusa de nome repetido com a mensagem da API, sem o
// prefixo genérico: desde 15/12/2026 o nome de serviço é único por projeto (a
// mensagem traz o ID do serviço que já usa o nome). nil para qualquer outro erro.
func serviceNameTaken(err error) error {
	var apiErr *api.APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != 409 || apiErr.Code != "RESOURCE_CONFLICT" {
		return nil
	}
	return fmt.Errorf("cannot create service: %s", apiErr.Message)
}
