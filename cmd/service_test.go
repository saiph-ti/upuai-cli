package cmd

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/upuai-cloud/cli/internal/api"
	"github.com/upuai-cloud/cli/internal/config"
)

// Dois serviços com o mesmo nome no projeto (o caso `tai-web` de 15/12/2026): a
// API lista do mais novo para o mais antigo, e o matcher pegava o primeiro.
var duplicatedServices = []api.AppService{
	{ID: "svc-new", Name: "tai-web", Type: "GITHUB", CreatedAt: "2026-12-07T12:00:00.000Z"},
	{ID: "svc-old", Name: "tai-web", Type: "GITHUB", CreatedAt: "2026-07-27T12:00:00.000Z"},
	{ID: "svc-api", Name: "api", Type: "GITHUB", CreatedAt: "2026-07-01T12:00:00.000Z"},
}

func TestMatchServiceRefExactIDAndUniqueName(t *testing.T) {
	tests := []struct{ ref, want string }{
		{"svc-old", "svc-old"},
		{"svc-new", "svc-new"},
		{"api", "svc-api"},
		{" API ", "svc-api"},
	}
	for _, tc := range tests {
		got, err := matchServiceRef(duplicatedServices, tc.ref)
		if err != nil || got.ID != tc.want {
			t.Fatalf("matchServiceRef(%q) = (%q, %v), quero %q", tc.ref, got.ID, err, tc.want)
		}
	}
	if _, err := matchServiceRef(duplicatedServices, "ghost"); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("nome inexistente deveria dar 'not found', veio %v", err)
	}
}

func TestMatchServiceRefAmbiguousNameAsksForID(t *testing.T) {
	for _, ref := range []string{"tai-web", "TAI-WEB", " tai-web "} {
		_, err := matchServiceRef(duplicatedServices, ref)
		if err == nil {
			t.Fatalf("matchServiceRef(%q): nome repetido tem de ser ambíguo, não escolher um", ref)
		}
		for _, want := range []string{"ambiguous", "svc-new", "svc-old", "2026-12-07", "2026-07-27"} {
			if !strings.Contains(err.Error(), want) {
				t.Fatalf("erro %q sem %q", err.Error(), want)
			}
		}
	}
}

func TestServiceRemoveRequiresExplicitEnvironment(t *testing.T) {
	prevEnv, prevRef := flagEnvironment, serviceRemoveRef
	t.Cleanup(func() { flagEnvironment, serviceRemoveRef = prevEnv, prevRef })
	flagEnvironment, serviceRemoveRef = "", ""

	err := serviceRemoveCmd.RunE(serviceRemoveCmd, []string{"api"})
	if err == nil || !strings.Contains(err.Error(), "-e <environment> is required") {
		t.Fatalf("sem -e o comando destrutivo tem de recusar, veio %v", err)
	}
	err = serviceRemoveCmd.RunE(serviceRemoveCmd, nil)
	if err == nil || !strings.Contains(err.Error(), "which service") {
		t.Fatalf("sem serviço tem de pedir o serviço, veio %v", err)
	}
}

// newRemoveAPI serve o proj-a com os serviços duplicados e registra cada DELETE.
func newRemoveAPI(t *testing.T, deletes *[]string) {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/projects/proj-a/environments", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[{"id":"env-a","name":"production"},{"id":"env-b","name":"staging"}]`))
	})
	mux.HandleFunc("/projects/proj-a/services", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[
			{"id":"svc-new","name":"tai-web","type":"GITHUB","createdAt":"2026-12-07T12:00:00.000Z"},
			{"id":"svc-old","name":"tai-web","type":"GITHUB","createdAt":"2026-07-27T12:00:00.000Z"},
			{"id":"svc-api","name":"api","type":"GITHUB","createdAt":"2026-07-01T12:00:00.000Z"}
		]`))
	})
	mux.HandleFunc("/projects/proj-a/services/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodDelete {
			http.NotFound(w, r)
			return
		}
		*deletes = append(*deletes, r.URL.RequestURI())
		if strings.Contains(r.URL.Path, "/svc-api/") {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusConflict)
			_, _ = w.Write([]byte(`{"statusCode":409,"error":"ConflictError","code":"OPERATION_NOT_ALLOWED","message":"This is the only environment of service \"api\" — use 'upuai service delete' to delete the service.","details":{"reason":"serviceLastEnvironment"}}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"serviceId":"svc-new","environmentId":"env-a","removedInstances":1}`))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("UPUAI_API_URL", srv.URL)
	t.Setenv(config.EnvTokenVar, "upua_ci_token")

	cfg := linkedConfig()
	cfg.ServiceID = "svc-api"
	linkDirectory(t, cfg)

	prevEnv, prevRef, prevYes, prevOut := flagEnvironment, serviceRemoveRef, flagYes, flagOutput
	t.Cleanup(func() {
		flagEnvironment, serviceRemoveRef, flagYes, flagOutput = prevEnv, prevRef, prevYes, prevOut
	})
	flagProject, workspacePinChecked, targetProjectDone = "", true, false
	flagEnvironment, serviceRemoveRef, flagYes, flagOutput = "production", "", true, "json"
}

func TestServiceRemoveTargetsOneEnvironment(t *testing.T) {
	var deletes []string
	newRemoveAPI(t, &deletes)

	// Nome ambíguo: recusa sem chamar a API de remoção.
	if err := serviceRemoveCmd.RunE(serviceRemoveCmd, []string{"tai-web"}); err == nil || !strings.Contains(err.Error(), "ambiguous") {
		t.Fatalf("nome ambíguo deveria recusar, veio %v", err)
	}
	if len(deletes) != 0 {
		t.Fatalf("nome ambíguo não pode chamar DELETE, chamou %v", deletes)
	}

	// Pelo ID, com -s: rota por ambiente, ambiente resolvido pelo -e.
	serviceRemoveRef = "svc-new"
	if err := serviceRemoveCmd.RunE(serviceRemoveCmd, nil); err != nil {
		t.Fatalf("remove por ID: %v", err)
	}
	if want := "/projects/proj-a/services/svc-new/environments/env-a"; len(deletes) != 1 || deletes[0] != want {
		t.Fatalf("DELETE = %v, quero [%s]", deletes, want)
	}

	// Último ambiente: a recusa da API chega com a mensagem dela.
	serviceRemoveRef = ""
	err := serviceRemoveCmd.RunE(serviceRemoveCmd, []string{"api"})
	if err == nil || !strings.Contains(err.Error(), "removal refused") || !strings.Contains(err.Error(), "service delete") {
		t.Fatalf("último ambiente deveria repassar a recusa, veio %v", err)
	}
}

func TestServiceNameTakenSurfacesTheAPIMessage(t *testing.T) {
	taken := &api.APIError{StatusCode: 409, Code: "RESOURCE_CONFLICT", Message: `A service named "tai-web" already exists in this project (svc-old).`}
	err := serviceNameTaken(taken)
	if err == nil || !strings.Contains(err.Error(), `"tai-web" already exists`) || strings.Contains(err.Error(), "API error") {
		t.Fatalf("recusa de nome deveria vir limpa, veio %v", err)
	}
	if serviceNameTaken(&api.APIError{StatusCode: 409, Code: "PLAN_LIMIT_SERVICES"}) != nil {
		t.Fatal("outro 409 não é nome repetido")
	}
	if serviceNameTaken(&api.APIError{StatusCode: 500, Code: "RESOURCE_CONFLICT"}) != nil {
		t.Fatal("só 409 conta")
	}
}
