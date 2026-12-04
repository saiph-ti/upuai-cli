package cmd

import (
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/upuai-cloud/cli/internal/api"
	"github.com/upuai-cloud/cli/internal/ui"
	"github.com/upuai-cloud/cli/internal/watcher"
)

var (
	deployWatchFlag       bool
	deployWaitFlag        bool
	deployWaitTimeoutFlag int
	deployService         string
	deployImageFlag       string
)

// imageSourceTypes are the service types (as the API lists them) deployed from a
// registry image. --image only applies to these: on a git or empty service it
// would silently turn the service into an image service.
var imageSourceTypes = map[string]struct{}{
	"docker":       {},
	"docker_image": {},
}

// terminalDeployStatuses mirrors the DeploymentStatus enum in
// apps/shared/src/types/deployment-types.ts. Polling stops once status hits
// any of these.
var terminalDeployStatuses = map[string]struct{}{
	"success":      {},
	"failed":       {},
	"cancelled":    {},
	"build_failed": {},
	"superseded":   {},
}

// failedDeployStatuses are terminal statuses that should yield a non-zero
// exit code from `upuai deploy --wait`. `superseded` is excluded — it just
// means a newer deploy raced ahead and is not itself a user-visible failure.
var failedDeployStatuses = map[string]struct{}{
	"failed":       {},
	"cancelled":    {},
	"build_failed": {},
}

var deployCmd = &cobra.Command{
	Use:   "deploy",
	Short: "Deploy the current project or a service",
	Long: `Deploy the current project to Upuai Cloud.

Triggers a new deployment for the linked project. By default the command
returns immediately after the API accepts the request; the build, release
phase, and rollout continue asynchronously. Pass --wait to poll until the
deployment reaches a terminal status (success, failed, cancelled,
build_failed, or superseded). Exit code is non-zero on failed, cancelled,
or build_failed.

For a service deployed from a registry image, --image sets the image before
deploying — the one-step update for CI:

  upuai deploy -p my-project -s mailpit -e production --image axllent/mailpit:v1.25.0 --wait --yes

Every deploy of an image service pulls the image again, so redeploying a
mutable tag (e.g. latest) picks up whatever the tag points to at that moment.

Use --watch for auto-redeploy on local file changes.`,
	RunE: func(cmd *cobra.Command, args []string) error {
		if err := requireAuth(); err != nil {
			return err
		}

		projectID, err := requireProject()
		if err != nil {
			return err
		}

		target, err := resolveEnvironment(api.NewClient(), projectID)
		if err != nil {
			return err
		}
		env := target.Name

		var serviceID string
		if deployImageFlag != "" {
			if deployWatchFlag {
				return fmt.Errorf("--image cannot be combined with --watch: --watch redeploys on local file changes, and an image service has no local source")
			}
			client := api.NewClient()
			setErr := ui.RunWithSpinner("Setting image "+deployImageFlag+"...", func() error {
				var imgErr error
				serviceID, imgErr = setServiceImage(client, projectID, deployService, deployImageFlag)
				return imgErr
			})
			if setErr != nil {
				return setErr
			}
		} else {
			// O serviço é opcional aqui: sem ele a API deploya o projeto. Por isso o
			// do diretório só entra quando o diretório É o alvo — com -p nomeando
			// outro projeto, mandar este serviceId montava um par projeto/serviço
			// cruzado, deployando o serviço errado sob o projeto certo.
			serviceID = linkedServiceForTarget()
			if deployService != "" {
				_, resolved, resolveErr := resolveServiceContext(deployService)
				if resolveErr != nil {
					return resolveErr
				}
				serviceID = resolved
			}
		}

		if err := runDeploy(projectID, env, serviceID); err != nil {
			return err
		}

		if deployWatchFlag {
			return runWatchMode(projectID, env, serviceID)
		}

		return nil
	},
}

// setServiceImage points an image service at ref and returns the service ID
// for the deploy that follows. The environment comes from resolveEnvironmentID
// — the same resolution (-e, linked directory, default, the project's only
// environment) that names the deploy's environment — so the image never lands
// in one environment while the deploy goes to another. The service is
// required: an image belongs to one service.
// The API only records the change (pending); the deploy pulls and rolls it out.
func setServiceImage(client *api.Client, projectID, serviceRef, ref string) (string, error) {
	if err := validateImageRef(ref); err != nil {
		return "", err
	}
	if serviceRef == "" {
		serviceRef = linkedServiceForTarget()
	}
	if serviceRef == "" {
		return "", fmt.Errorf("--image needs a service: pass -s <service> or run from a directory linked to one")
	}
	envID, err := resolveEnvironmentID(client, projectID)
	if err != nil {
		return "", err
	}
	services, err := client.ListServices(projectID)
	if err != nil {
		return "", fmt.Errorf("list services: %w", err)
	}
	svc, err := matchServiceRef(services, serviceRef)
	if err != nil {
		return "", err
	}
	if _, ok := imageSourceTypes[svc.Type]; !ok {
		return "", fmt.Errorf("service %q is deployed from %s, not from an image — --image only updates image services (change its source in the dashboard)", svc.Name, svc.Type)
	}
	if err := client.SetImageSource(envID, svc.ID, ref); err != nil {
		return "", fmt.Errorf("set image on %q: %w", svc.Name, err)
	}
	return svc.ID, nil
}

// validateImageRef catches the references a script builds wrong — an empty tag
// or digest from a lookup that found nothing — before they become a pending
// change and a failed deploy.
func validateImageRef(ref string) error {
	if ref == "" || strings.ContainsAny(ref, " \t\n") {
		return fmt.Errorf("invalid image reference %q", ref)
	}
	if strings.HasSuffix(ref, ":") || strings.HasSuffix(ref, "@") {
		return fmt.Errorf("invalid image reference %q: empty tag or digest", ref)
	}
	return nil
}

func runDeploy(projectID, env, serviceID string) error {
	client := api.NewClient()
	var deployment *api.Deployment

	err := ui.RunWithSpinner("Deploying to "+env+"...", func() error {
		var deployErr error
		deployment, deployErr = client.Deploy(projectID, &api.DeployRequest{
			Environment: env,
			ServiceID:   serviceID,
		})
		return deployErr
	})
	if err != nil {
		return fmt.Errorf("deployment failed: %w", err)
	}

	format := getOutputFormat()

	// When --wait is set, replace the immediate-return semantics with a poll
	// loop. The terminal Deployment becomes the value rendered/JSON-printed.
	if deployWaitFlag {
		final, waitErr := waitForDeployment(client, deployment.ID, format)
		if waitErr != nil {
			return waitErr
		}
		deployment = final
		if _, isFail := failedDeployStatuses[strings.ToLower(deployment.Status)]; isFail {
			// Surface a mensagem acionável da API (failureSummary) — ex: repo
			// privado sem credencial git pede pra conectar no dashboard. Sem
			// isso o usuário só veria "ended with status failed".
			if deployment.ErrorMessage != "" && format != ui.FormatJSON {
				fmt.Println()
				ui.PrintError(deployment.ErrorMessage)
			}
			// Non-zero exit so CI / agents can branch on outcome.
			return fmt.Errorf("deployment %s ended with status %q", deployment.ID, deployment.Status)
		}
	}

	if format == ui.FormatJSON {
		ui.PrintJSON(deployment)
		return nil
	}

	fmt.Println()
	if deployWaitFlag {
		ui.PrintSuccess(fmt.Sprintf("Deployment %s", strings.ToLower(deployment.Status)))
	} else {
		ui.PrintSuccess("Deployment triggered!")
	}
	fmt.Println()
	kv := []string{
		"Deployment", deployment.ID,
		"Status", deployment.Status,
	}
	// Builder default is railpack for every deploy regardless of repo content.
	// dockerfile is opt-in only — set explicitly via `upuai config set
	// --builder dockerfile`. Having a Dockerfile in the repo does NOT change
	// the build. We surface the resolved value once the orchestrator persists
	// it on the deployment row.
	if deployment.Builder != "" {
		kv = append(kv, "Builder", deployment.Builder)
		if deployment.DockerfilePath != "" {
			kv = append(kv, "Dockerfile", deployment.DockerfilePath)
		}
	} else {
		kv = append(kv, "Builder", "railpack (default)")
	}
	if deployment.URL != "" {
		kv = append(kv, "URL", deployment.URL)
	}
	ui.PrintKeyValue(kv...)
	fmt.Println()
	if !deployWaitFlag {
		ui.PrintInfo("Pass --wait to block until the deployment reaches a terminal status.")
	}
	ui.PrintInfo("Switch to dockerfile (opt-in): `upuai config set --builder dockerfile --dockerfile-path Dockerfile`")
	fmt.Println()

	return nil
}

// deployPollInterval é o intervalo entre consultas do --wait. var em vez de
// const só para o teste comprimir o relógio.
var deployPollInterval = 3 * time.Second

// waitForDeployment polls GetDeployment every 3 seconds until the deployment
// hits a terminal status or the --wait-timeout expires. Prints status
// transitions to stderr in text mode; stays silent in JSON mode (caller does
// the rendering).
func waitForDeployment(client *api.Client, deployID string, format ui.OutputFormat) (*api.Deployment, error) {
	return waitForDeploymentWithin(client, deployID, format, time.Duration(deployWaitTimeoutFlag)*time.Second)
}

// waitForDeploymentWithin é o waitForDeployment com teto explícito — para
// comandos com o próprio --wait-timeout (ex: `db update`).
//
// timeout <= 0 = SEM teto no cliente: espera até o deployment chegar a um status
// terminal. É o default do `deploy`/`up`, e não por comodidade: quem encerra um
// deploy é a plataforma (todo deploy termina — sucesso, falha ou o teto dela), e
// um teto do CLI menor que um deploy legítimo transforma sucesso em erro. O
// default foi 300s até a v0.26: medido em produção (2026-10), 52% dos deploys
// bem-sucedidos levavam mais que isso da criação ao fim (mediana 314s, p90 711s)
// — `--wait` saía com "timed out" e código de erro para um deploy que concluía
// segundos depois.
func waitForDeploymentWithin(client *api.Client, deployID string, format ui.OutputFormat, timeout time.Duration) (*api.Deployment, error) {
	var deadline time.Time
	if timeout > 0 {
		deadline = time.Now().Add(timeout)
	}
	lastStatus := ""

	for {
		dep, err := client.GetDeployment(deployID)
		if err != nil {
			return nil, fmt.Errorf("polling deployment %s: %w", deployID, err)
		}

		status := strings.ToLower(dep.Status)
		if status != lastStatus {
			if format != ui.FormatJSON {
				ui.PrintInfo(fmt.Sprintf("→ %s", dep.Status))
			}
			lastStatus = status
		}

		if _, terminal := terminalDeployStatuses[status]; terminal {
			return dep, nil
		}

		if !deadline.IsZero() && time.Now().After(deadline) {
			return dep, fmt.Errorf("stopped waiting after %s (--wait-timeout): deployment %s is still %s — it keeps running on the platform; follow it with `upuai logs` or `upuai status`", timeout, deployID, dep.Status)
		}

		time.Sleep(deployPollInterval)
	}
}

func runWatchMode(projectID, env, serviceID string) error {
	fmt.Println()
	ui.PrintInfo("Watching for file changes... (press Ctrl+C to stop)")
	fmt.Println()

	deployCount := 0
	return watcher.Watch(".", 500*time.Millisecond, func() error {
		deployCount++
		fmt.Printf("\n%s File change detected (deploy #%d)\n",
			ui.Info.Render("→"), deployCount)
		return runDeploy(projectID, env, serviceID)
	})
}

func init() {
	deployCmd.Flags().BoolVarP(&deployWatchFlag, "watch", "w", false, "Watch for changes and auto-redeploy")
	deployCmd.Flags().StringVar(&deployImageFlag, "image", "", "Set the image of an image service before deploying (e.g. nginx:1.27 or ghcr.io/org/app@sha256:...). Requires -s or a linked service")
	deployCmd.Flags().BoolVar(&deployWaitFlag, "wait", false, "Block until the deployment reaches a terminal status (success, failed, cancelled, build_failed, superseded). Exits non-zero on failure.")
	deployCmd.Flags().IntVar(&deployWaitTimeoutFlag, "wait-timeout", 0, "Maximum seconds to wait when --wait is set (default 0 = no limit: waits until the deployment reaches a terminal status)")
	deployCmd.Flags().StringVarP(&deployService, "service", "s", "", "Service name, slug, or ID (overrides linked service)")
	rootCmd.AddCommand(deployCmd)
}
