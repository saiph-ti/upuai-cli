package cmd

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"
	"github.com/upuai-cloud/cli/internal/api"
	"github.com/upuai-cloud/cli/internal/config"
	"github.com/upuai-cloud/cli/internal/detect"
	"github.com/upuai-cloud/cli/internal/git"
	"github.com/upuai-cloud/cli/internal/ui"
)

var (
	flagInitName      string
	flagInitFramework string
	flagInitRepo      string
	flagInitBranch    string
	flagInitRootDir   string
	flagInitImage     string
)

var initCmd = &cobra.Command{
	Use:   "init",
	Short: "Initialize a new Upuai Cloud project",
	Long: `Initialize a new Upuai Cloud project in the current directory.

Auto-detects your framework and creates a project configuration.
If a project already exists, use 'upuai link' instead.

By default the new project's service has no source (type=empty) — connect it
later via the dashboard or 'upuai add --type github ...'. To create the service
with a source in a single step, pass --repo (github), or --image (docker image).

The service goes into the environment the project is born with (production).
-e <name> puts it in another environment, created when the project does not
have it — plans with a one-environment limit, like the free trial, refuse that.
If any step fails after the project was created, init removes the project, so
a retry starts clean.

Examples:
  upuai init                                                # interactive
  upuai init --name my-app --framework Next.js --yes        # CLI-only, empty service
  upuai init --name my-app --repo gbmiranda/site --yes      # github service ready to deploy
  upuai init --name api --repo org/monorepo --root-dir apps/api --branch main --yes
  upuai init --name web --image nginx:1.27 --yes            # docker_image service`,
	RunE: func(cmd *cobra.Command, args []string) error {
		if err := requireAuth(); err != nil {
			return err
		}

		if config.ProjectConfigExists() {
			cfg, _ := config.LoadProjectConfig()
			if cfg != nil && cfg.ProjectID != "" {
				ui.PrintWarning(fmt.Sprintf("Project already initialized: %s", cfg.ProjectName))
				ui.PrintInfo("Use 'upuai link' to link to a different project")
				return nil
			}
		}

		// Mutually-exclusive source flags
		if flagInitRepo != "" && flagInitImage != "" {
			return fmt.Errorf("--repo and --image are mutually exclusive")
		}

		ui.PrintBanner()

		var err error

		// Auto-detect framework
		frameworkName := flagInitFramework
		if frameworkName == "" {
			result := detect.DetectFramework(".")
			if result.Matched {
				frameworkName = result.Framework.Name
				ui.PrintSuccess("Detected framework: " + ui.Accent.Render(frameworkName))
			} else if flagYes {
				// Strict non-interactive: prefer a clean error over a hung prompt.
				return fmt.Errorf("could not auto-detect framework; pass --framework <name> (e.g. \"Next.js\", \"Node.js\", \"Go\") or run without --yes")
			} else {
				ui.PrintWarning("Could not auto-detect framework")
				detected := detect.ListDetectedFrameworks(".")
				if len(detected) > 0 {
					names := make([]string, len(detected))
					for i, fw := range detected {
						names[i] = fw.Name
					}
					frameworkName, err = ui.SelectOne("Select your framework:", names)
					if err != nil {
						return err
					}
				} else {
					frameworkName, err = ui.InputText("Framework name", "Node.js")
					if err != nil {
						return err
					}
				}
			}
		}

		// Get project name
		projectName := flagInitName
		if projectName == "" {
			if flagYes {
				return fmt.Errorf("--name is required when --yes is set (e.g. --name my-app)")
			}
			projectName, err = ui.InputText("Project name", "my-project")
			if err != nil {
				return err
			}
		}
		if projectName == "" {
			return fmt.Errorf("project name is required")
		}

		// Resolve service source from flags. github requires repo to be in
		// canonical owner/repo form — reuse the helper from 'add' so both
		// commands share normalization (URLs / SSH / trailing .git).
		serviceType := "empty"
		var serviceSource *api.ServiceSourceConfig
		if flagInitRepo != "" {
			repo, detected, parseErr := git.ParseRepoWithProvider(flagInitRepo)
			if parseErr != nil {
				return fmt.Errorf("--repo: %w", parseErr)
			}
			branch := flagInitBranch
			if branch == "" {
				branch = "main"
			}
			// Provider detectado pelo host (github.com/gitlab.com); shorthand
			// owner/repo sem host cai no default github. init não tem --type.
			provider, resolveErr := git.ResolveProvider("", detected)
			if resolveErr != nil {
				return fmt.Errorf("--repo: %w", resolveErr)
			}
			serviceType = provider
			serviceSource = &api.ServiceSourceConfig{
				Repo:          repo,
				Branch:        branch,
				RootDirectory: git.NormalizeRootDir(flagInitRootDir),
			}
		} else if flagInitImage != "" {
			serviceType = "docker_image"
			serviceSource = &api.ServiceSourceConfig{Image: flagInitImage}
		}

		// Create project on API
		client := api.NewClient()
		var project *api.Project

		err = ui.RunWithSpinner("Creating project...", func() error {
			var createErr error
			project, createErr = client.CreateProject(&api.CreateProjectRequest{
				Name: projectName,
			})
			return createErr
		})
		if err != nil {
			return fmt.Errorf("failed to create project: %w", err)
		}

		env, service, err := setUpInitProject(client, project.ID, flagEnvironment, &api.CreateServiceRequest{
			Name:   projectName,
			Type:   serviceType,
			Source: serviceSource,
		})
		if err != nil {
			return rollbackInitProject(client, project, err)
		}

		// Save local config. O projeto acabou de ser criado no workspace ativo da
		// sessão, então o claim é a fonte correta do pin — sem round-trip extra.
		workspaceID, workspaceName := activeWorkspacePin()

		projectCfg := &config.ProjectConfig{
			ProjectID:     project.ID,
			ProjectName:   project.Name,
			WorkspaceID:   workspaceID,
			WorkspaceName: workspaceName,
			ServiceID:     service.ID,
			ServiceName:   service.Name,
			EnvironmentID: env.ID,
			Environment:   env.Name,
			Framework:     frameworkName,
		}
		if err := config.SaveProjectConfig(projectCfg); err != nil {
			return rollbackInitProject(client, project, fmt.Errorf("failed to save project config: %w", err))
		}

		fmt.Println()
		ui.PrintSuccess("Project initialized!")
		fmt.Println()
		kv := []string{
			"Project", project.Name,
			"ID", project.ID,
			"Service", service.Name,
			"Type", service.Type,
		}
		if serviceSource != nil {
			if serviceSource.Repo != "" {
				kv = append(kv, "Repo", serviceSource.Repo+"@"+serviceSource.Branch)
				if serviceSource.RootDirectory != "" {
					kv = append(kv, "Root dir", serviceSource.RootDirectory)
				}
			}
			if serviceSource.Image != "" {
				kv = append(kv, "Image", serviceSource.Image)
			}
		}
		kv = append(kv, "Environment", env.Name, "Framework", frameworkName)
		ui.PrintKeyValue(kv...)
		fmt.Println()
		if serviceType == "empty" {
			ui.PrintInfo("Next steps:")
			fmt.Println("  1. Attach a source: " + ui.Accent.Render("upuai add --type github --repo <owner>/<repo>") + " or use the dashboard")
			fmt.Println("  2. Re-link to the new service: " + ui.Accent.Render("upuai link "+project.ID+" --service <name>"))
			fmt.Println("  3. Deploy: " + ui.Accent.Render("upuai deploy --wait"))
		} else {
			ui.PrintInfo("Next steps:")
			fmt.Println("  1. Run " + ui.Accent.Render("upuai deploy --wait") + " to deploy your application")
			fmt.Println("  2. Run " + ui.Accent.Render("upuai status") + " to check project status")
		}
		fmt.Println()

		return nil
	},
}

// initEnvironment decide onde o init põe o primeiro serviço. Sem -e é o ambiente
// com que o projeto nasce (a API cria "production" junto com o projeto); com -e é
// o ambiente pedido, por nome ou ID, e create=true quando o projeto ainda não o
// tem. O default global (defaultEnvironment, "staging") não entra aqui: num
// projeto recém-criado ele criava um segundo ambiente que o teste grátis (um
// ambiente por projeto) recusa.
func initEnvironment(envs []api.Environment, requested string) (env api.Environment, create bool) {
	if requested != "" {
		for _, e := range envs {
			if e.ID == requested || strings.EqualFold(e.Name, requested) {
				return e, false
			}
		}
		return api.Environment{Name: requested}, true
	}
	for _, e := range envs {
		if strings.EqualFold(e.Name, defaultProjectEnvironment) {
			return e, false
		}
	}
	if len(envs) > 0 {
		return envs[0], false
	}
	return api.Environment{Name: defaultProjectEnvironment}, true
}

// defaultProjectEnvironment é o ambiente que a API cria junto com todo projeto.
const defaultProjectEnvironment = "production"

// setUpInitProject resolve o ambiente e cria o primeiro serviço de um projeto
// recém-criado. O chamador desfaz o projeto se der erro.
func setUpInitProject(client *api.Client, projectID, requestedEnv string, svc *api.CreateServiceRequest) (api.Environment, *api.AppService, error) {
	var envs []api.Environment
	err := ui.RunWithSpinner("Setting up environment...", func() error {
		var listErr error
		envs, listErr = client.ListEnvironments(projectID)
		return listErr
	})
	if err != nil {
		return api.Environment{}, nil, fmt.Errorf("failed to list environments: %w", err)
	}

	env, create := initEnvironment(envs, requestedEnv)
	if create {
		var created *api.Environment
		err = ui.RunWithSpinner("Creating environment "+env.Name+"...", func() error {
			var createErr error
			created, createErr = client.CreateEnvironment(projectID, &api.CreateEnvironmentRequest{Name: env.Name})
			return createErr
		})
		if err != nil {
			return api.Environment{}, nil, fmt.Errorf("failed to create environment %q: %w", env.Name, err)
		}
		env = *created
	}

	req := *svc
	req.EnvironmentID = env.ID
	var service *api.AppService
	err = ui.RunWithSpinner("Creating service...", func() error {
		var createErr error
		service, createErr = client.CreateService(projectID, &req)
		return createErr
	})
	if err != nil {
		return api.Environment{}, nil, fmt.Errorf("failed to create service: %w", err)
	}
	return env, service, nil
}

// rollbackInitProject desfaz o CreateProject quando um passo seguinte do init
// falha: init termina inteiro ou não deixa nada. Um projeto vazio que sobrava
// bloqueava a nova tentativa nos planos com limite de projetos (o teste grátis
// tem um).
func rollbackInitProject(client *api.Client, project *api.Project, cause error) error {
	if err := client.DeleteProject(project.ID); err != nil {
		return fmt.Errorf("%w\nthe project %q (%s) was created but could not be removed (%v) — remove it with: upuai delete -p %s --yes",
			cause, project.Name, project.ID, err, project.ID)
	}
	return fmt.Errorf("%w\nnothing was left behind: the project %q was removed", cause, project.Name)
}

func init() {
	initCmd.Flags().StringVar(&flagInitName, "name", "", "Project name (skips prompt)")
	initCmd.Flags().StringVar(&flagInitFramework, "framework", "", "Framework name (skips detection)")
	initCmd.Flags().StringVar(&flagInitRepo, "repo", "", "Git repo as 'owner/repo' ou URL (github.com/gitlab.com) — o tipo é detectado pelo host")
	initCmd.Flags().StringVar(&flagInitBranch, "branch", "", "Git branch (used with --repo, default: main)")
	initCmd.Flags().StringVar(&flagInitRootDir, "root-dir", "", "Root directory within the repo (for monorepos, e.g. apps/api; . builds from the repo root)")
	initCmd.Flags().StringVar(&flagInitImage, "image", "", "Docker image to deploy (e.g. nginx:1.27) — creates a docker_image-type service; mutually exclusive with --repo")
	rootCmd.AddCommand(initCmd)
}
