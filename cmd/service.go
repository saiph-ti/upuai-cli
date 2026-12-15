package cmd

import (
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/cobra"
	"github.com/upuai-cloud/cli/internal/api"
	"github.com/upuai-cloud/cli/internal/config"
	"github.com/upuai-cloud/cli/internal/ui"
)

var serviceCmd = &cobra.Command{
	Use:   "service",
	Short: "Manage individual services",
	Long: `Operate on a single service within the current project.

Examples:
  upuai service delete api
  upuai service remove -s api -e staging`,
}

var serviceDeleteCmd = &cobra.Command{
	Use:   "delete <name>",
	Short: "Permanently delete a single service (keeps the project)",
	Long: `Delete one service and all of its resources — deployments, volumes, bucket
attachments, cluster workloads and domains — without touching the rest of the
project.

The cluster teardown runs in the background: the command returns as soon as the
request is accepted and the service shows as "Deleting" until it finishes.

The service can be restored from the project's deleted services for 30 days,
which brings back variables, domains and build config. Volumes are NOT restored:
their disks are erased on delete.

This is the per-service counterpart to 'upuai delete' (whole project) and
'upuai down' (stop the deployment but keep the service).

<name> matches a service by name, slug, or ID within the current project.

Examples:
  upuai service delete api
  upuai service delete worker --yes`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		if err := requireAuth(); err != nil {
			return err
		}
		projectID, err := requireProject()
		if err != nil {
			return err
		}
		serviceRef := args[0]

		client := api.NewClient()

		// Resolve <name> → serviceID client-side (the API is ID-only). Match by
		// ID, name, or slug — same rule as resolveServiceContext, but project-
		// scoped: delete needs projectID+serviceID, not an environment.
		var services []api.AppService
		err = ui.RunWithSpinner("Resolving service...", func() error {
			var listErr error
			services, listErr = client.ListServices(projectID)
			return listErr
		})
		if err != nil {
			return fmt.Errorf("failed to list services: %w", err)
		}

		// Nome repetido é ambíguo: erro com os IDs (matchServiceRef). Antes este laço
		// apagava o primeiro que casasse — o mais novo, pela ordem da API.
		match, err := matchServiceRef(services, serviceRef)
		if err != nil {
			return err
		}
		target := &match

		if !flagYes {
			ok, err := ui.Confirm(fmt.Sprintf(
				"Delete service %q? This removes its deployments, buckets and domains, and erases its volumes for good. The service itself can be restored for 30 days.",
				target.Name,
			))
			if err != nil {
				return err
			}
			if !ok {
				ui.PrintInfo("Cancelled")
				return nil
			}
		}

		err = ui.RunWithSpinner("Requesting deletion...", func() error {
			return client.DeleteService(projectID, target.ID)
		})
		if err != nil {
			// 409 = the API refused the request up front: a bucket service whose
			// MinIO bucket cannot be identified, or a database still referenced by
			// other services (re-run with --force there). The cluster teardown
			// itself runs on a queue and never answers this request.
			if apiErr, ok := err.(*api.APIError); ok && apiErr.StatusCode == 409 {
				return fmt.Errorf("deletion refused: %s", apiErr.Message)
			}
			return fmt.Errorf("failed to delete service: %w", err)
		}

		// If the deleted service was the one linked in .upuai/config.json, unlink
		// it so later commands don't target a ghost service.
		if cfg, _ := config.LoadProjectConfig(); cfg != nil && cfg.ServiceID == target.ID {
			_ = config.UpdateProjectConfig(func(c *config.ProjectConfig) {
				c.ServiceID = ""
				c.ServiceName = ""
			})
		}

		// A exclusão é assíncrona desde 2026-08-24: a API aceita o pedido (202) e o
		// teardown do cluster roda numa fila — num banco gerenciado ele leva
		// minutos. Dizer "deleted" aqui seria mentira; o estado real aparece na
		// interface (o serviço fica em "Excluindo") e em `upuai status`.
		format := getOutputFormat()
		if format == ui.FormatJSON {
			ui.PrintJSON(map[string]interface{}{
				"deletionRequested": true,
				"serviceId":         target.ID,
				"name":              target.Name,
			})
			return nil
		}
		ui.PrintSuccess(fmt.Sprintf("Deletion of %s started — it keeps running in the background", target.Name))
		return nil
	},
}

var serviceRemoveRef string

var serviceRemoveCmd = &cobra.Command{
	Use:   "remove [<name|id>] -e <environment>",
	Short: "Remove a service from ONE environment (keeps it in the others)",
	Long: `Remove one service from a single environment. Its workload, domains,
variables, deployments and image repository in that environment are removed for
good; the service and its copies in the other environments are kept.

-e is required: the environment is never taken from the linked directory or the
default for this command.

Refused when:
  - it is the service's last environment (use 'upuai service delete');
  - the service is a managed database or a bucket (not supported per environment);
  - a volume is attached to it in that environment (remove the volume first);
  - a deploy is in progress there (wait or cancel it).

The service can be given as an argument or with -s. A name that more than one
service in the project uses is ambiguous: pass the service ID.

Examples:
  upuai service remove -s tai-web -e production
  upuai service remove cmxdu7ype00tw0nszijutrtc9 -e production --yes`,
	Args: cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		serviceRef := serviceRemoveRef
		if len(args) == 1 {
			if serviceRef != "" && serviceRef != args[0] {
				return fmt.Errorf("service given twice (%q and -s %q) — pass only one", args[0], serviceRef)
			}
			serviceRef = args[0]
		}
		if strings.TrimSpace(serviceRef) == "" {
			return fmt.Errorf("which service? pass it as an argument or with -s <name|id>")
		}
		// Destrutivo: o ambiente tem de ser nomeado. resolveEnvironment cairia no
		// ambiente linkado, no padrão ou no único — aqui isso apagaria o alvo errado.
		if strings.TrimSpace(flagEnvironment) == "" {
			return fmt.Errorf("-e <environment> is required: name the environment to remove the service from")
		}
		if err := requireAuth(); err != nil {
			return err
		}
		projectID, err := requireProject()
		if err != nil {
			return err
		}

		client := api.NewClient()

		var services []api.AppService
		var env api.Environment
		err = ui.RunWithSpinner("Resolving service and environment...", func() error {
			var listErr error
			services, listErr = client.ListServices(projectID)
			if listErr != nil {
				return fmt.Errorf("list services: %w", listErr)
			}
			env, listErr = resolveEnvironment(client, projectID)
			return listErr
		})
		if err != nil {
			return err
		}
		target, err := matchServiceRef(services, serviceRef)
		if err != nil {
			return err
		}

		if !flagYes {
			ok, err := ui.Confirm(fmt.Sprintf(
				"Remove service %q (%s) from environment %q? Its workload, domains, variables and deployments in %q are removed for good. The other environments keep the service.",
				target.Name, target.ID, env.Name, env.Name,
			))
			if err != nil {
				return err
			}
			if !ok {
				ui.PrintInfo("Cancelled")
				return nil
			}
		}

		var resp *api.RemoveFromEnvironmentResponse
		err = ui.RunWithSpinner(fmt.Sprintf("Removing %s from %s...", target.Name, env.Name), func() error {
			var rmErr error
			resp, rmErr = client.RemoveServiceFromEnvironment(projectID, target.ID, env.ID, false)
			return rmErr
		})
		if err != nil {
			var apiErr *api.APIError
			if errors.As(err, &apiErr) && (apiErr.StatusCode == 409 || apiErr.StatusCode == 404) {
				return fmt.Errorf("removal refused: %s", apiErr.Message)
			}
			return fmt.Errorf("failed to remove service from %s: %w", env.Name, err)
		}

		// O diretório linkado a este serviço NESTE ambiente aponta para uma
		// instância que não existe mais: avisa em vez de mexer no config.
		if cfg, _ := config.LoadProjectConfig(); cfg != nil && cfg.ServiceID == target.ID && cfg.EnvironmentID == env.ID {
			ui.PrintNotice(fmt.Sprintf("This directory was linked to %s in %s — run 'upuai link' or 'upuai env switch' to pick another target.", target.Name, env.Name))
		}

		if getOutputFormat() == ui.FormatJSON {
			ui.PrintJSON(map[string]interface{}{
				"removed":          true,
				"serviceId":        target.ID,
				"name":             target.Name,
				"environmentId":    env.ID,
				"environment":      env.Name,
				"removedInstances": resp.RemovedInstances,
			})
			return nil
		}
		ui.PrintSuccess(fmt.Sprintf("Removed %s from %s — the other environments keep it", target.Name, env.Name))
		return nil
	},
}

func init() {
	serviceRemoveCmd.Flags().StringVarP(&serviceRemoveRef, "service", "s", "", "Service name, slug, or ID")
	serviceCmd.AddCommand(serviceDeleteCmd)
	serviceCmd.AddCommand(serviceRemoveCmd)
	rootCmd.AddCommand(serviceCmd)
}
