package cmd

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/upuai-cloud/cli/internal/api"
	"github.com/upuai-cloud/cli/internal/config"
)

// initAPI é a API falsa do `upuai init`: o projeto nasce com "production" (como
// na API real) e cada passo pode falhar sob comando do teste.
type initAPI struct {
	failEnvCreate  bool
	failService    bool
	failDelete     bool
	envCreates     []string
	serviceEnvIDs  []string
	deletedProject []string
}

func (f *initAPI) start(t *testing.T) {
	t.Helper()
	mux := http.NewServeMux()
	writeJSON := func(w http.ResponseWriter, status int, body string) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}
	mux.HandleFunc("POST /projects", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusCreated, `{"id":"proj-new","name":"my-app","slug":"my-app"}`)
	})
	mux.HandleFunc("GET /projects/proj-new/environments", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, `[{"id":"env-prod","projectId":"proj-new","name":"production"}]`)
	})
	mux.HandleFunc("POST /projects/proj-new/environments", func(w http.ResponseWriter, r *http.Request) {
		var req api.CreateEnvironmentRequest
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &req)
		f.envCreates = append(f.envCreates, req.Name)
		if f.failEnvCreate {
			writeJSON(w, http.StatusForbidden, `{"error":"PLAN_LIMIT_ENVIRONMENTS","message":"Environment limit reached"}`)
			return
		}
		writeJSON(w, http.StatusCreated, `{"id":"env-new","projectId":"proj-new","name":"`+req.Name+`"}`)
	})
	mux.HandleFunc("POST /projects/proj-new/services", func(w http.ResponseWriter, r *http.Request) {
		var req api.CreateServiceRequest
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &req)
		f.serviceEnvIDs = append(f.serviceEnvIDs, req.EnvironmentID)
		if f.failService {
			writeJSON(w, http.StatusForbidden, `{"error":"PLAN_LIMIT_SERVICES","message":"Service limit reached"}`)
			return
		}
		writeJSON(w, http.StatusCreated, `{"id":"svc-new","name":"my-app","type":"empty"}`)
	})
	mux.HandleFunc("DELETE /projects/proj-new", func(w http.ResponseWriter, r *http.Request) {
		f.deletedProject = append(f.deletedProject, "proj-new")
		if f.failDelete {
			writeJSON(w, http.StatusInternalServerError, `{"error":"INTERNAL_ERROR","message":"boom"}`)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("UPUAI_API_URL", srv.URL)
	t.Setenv(config.EnvTokenVar, "upua_ci_token")
	t.Chdir(t.TempDir())
}

// runInit roda `upuai init --name my-app --framework Node.js --yes [-e env]`.
func runInit(t *testing.T, env string) error {
	t.Helper()
	prevName, prevFw, prevRepo, prevImage := flagInitName, flagInitFramework, flagInitRepo, flagInitImage
	prevYes, prevEnv, prevProject := flagYes, flagEnvironment, flagProject
	t.Cleanup(func() {
		flagInitName, flagInitFramework, flagInitRepo, flagInitImage = prevName, prevFw, prevRepo, prevImage
		flagYes, flagEnvironment, flagProject = prevYes, prevEnv, prevProject
	})
	flagInitName, flagInitFramework, flagInitRepo, flagInitImage = "my-app", "Node.js", "", ""
	flagYes, flagEnvironment, flagProject = true, env, ""
	return initCmd.RunE(initCmd, nil)
}

// TestInitUsesTheEnvironmentTheProjectIsBornWith trava o defeito do teste
// grátis: sem -e, init criava um ambiente "staging" (o default global) num
// projeto que já nasce com "production"; o plano FREE (um ambiente por projeto)
// recusava e sobrava um projeto vazio que bloqueava a nova tentativa.
func TestInitUsesTheEnvironmentTheProjectIsBornWith(t *testing.T) {
	f := &initAPI{failEnvCreate: true}
	f.start(t)

	if err := runInit(t, ""); err != nil {
		t.Fatalf("init sem -e: %v", err)
	}
	if len(f.envCreates) != 0 {
		t.Fatalf("init sem -e criou ambiente(s) %v; quero usar o production existente", f.envCreates)
	}
	if strings.Join(f.serviceEnvIDs, ",") != "env-prod" {
		t.Fatalf("serviço criado em %v, quero env-prod", f.serviceEnvIDs)
	}
	cfg, err := config.LoadProjectConfig()
	if err != nil || cfg == nil {
		t.Fatalf("config do projeto: (%v, %v)", cfg, err)
	}
	if cfg.EnvironmentID != "env-prod" || cfg.Environment != "production" || cfg.ServiceID != "svc-new" {
		t.Fatalf("config gravado = %+v, quero production/env-prod/svc-new", cfg)
	}
	if len(f.deletedProject) != 0 {
		t.Fatalf("init bem-sucedido apagou o projeto")
	}
}

func TestInitWithEnvironmentFlagCreatesIt(t *testing.T) {
	f := &initAPI{}
	f.start(t)

	if err := runInit(t, "staging"); err != nil {
		t.Fatalf("init -e staging: %v", err)
	}
	if strings.Join(f.envCreates, ",") != "staging" || strings.Join(f.serviceEnvIDs, ",") != "env-new" {
		t.Fatalf("ambientes criados %v, serviço em %v; quero staging e env-new", f.envCreates, f.serviceEnvIDs)
	}
}

func TestInitWithExistingEnvironmentFlagDoesNotCreate(t *testing.T) {
	f := &initAPI{}
	f.start(t)

	if err := runInit(t, "Production"); err != nil {
		t.Fatalf("init -e Production: %v", err)
	}
	if len(f.envCreates) != 0 || strings.Join(f.serviceEnvIDs, ",") != "env-prod" {
		t.Fatalf("ambientes criados %v, serviço em %v; quero nenhum e env-prod", f.envCreates, f.serviceEnvIDs)
	}
}

// Um passo que falha depois do CreateProject desfaz o projeto: init termina
// inteiro ou não deixa nada (nem projeto na API, nem .upuai/config.json).
func TestInitRollsBackTheProjectWhenALaterStepFails(t *testing.T) {
	cases := []struct {
		name string
		api  initAPI
		env  string
		want string
	}{
		{"ambiente recusado pelo plano", initAPI{failEnvCreate: true}, "staging", "failed to create environment \"staging\""},
		{"serviço recusado", initAPI{failService: true}, "", "failed to create service"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := tc.api
			f.start(t)

			err := runInit(t, tc.env)
			if err == nil {
				t.Fatal("init deveria falhar")
			}
			if !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "nothing was left behind") {
				t.Fatalf("erro = %q; quero a causa (%q) e o aviso de que o projeto foi removido", err, tc.want)
			}
			if strings.Join(f.deletedProject, ",") != "proj-new" {
				t.Fatalf("DELETE do projeto = %v, quero [proj-new]", f.deletedProject)
			}
			if _, statErr := os.Stat(".upuai/config.json"); !os.IsNotExist(statErr) {
				t.Fatalf("init que falhou deixou .upuai/config.json (stat err = %v)", statErr)
			}
		})
	}
}

func TestInitRollbackFailureTellsHowToRemoveTheProject(t *testing.T) {
	f := &initAPI{failService: true, failDelete: true}
	f.start(t)

	err := runInit(t, "")
	if err == nil {
		t.Fatal("init deveria falhar")
	}
	for _, want := range []string{"failed to create service", "could not be removed", "upuai delete -p proj-new --yes"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("erro = %q; falta %q", err, want)
		}
	}
}

func TestInitEnvironmentChoice(t *testing.T) {
	prod := api.Environment{ID: "env-prod", Name: "production"}
	dev := api.Environment{ID: "env-dev", Name: "development"}
	cases := []struct {
		name       string
		envs       []api.Environment
		requested  string
		wantName   string
		wantID     string
		wantCreate bool
	}{
		{"sem -e usa production", []api.Environment{dev, prod}, "", "production", "env-prod", false},
		{"sem -e e sem production usa o único", []api.Environment{dev}, "", "development", "env-dev", false},
		{"sem -e e sem ambiente cria production", nil, "", "production", "", true},
		{"-e por nome sem diferenciar caixa", []api.Environment{prod, dev}, "DEVELOPMENT", "development", "env-dev", false},
		{"-e por ID", []api.Environment{prod, dev}, "env-dev", "development", "env-dev", false},
		{"-e ausente cria", []api.Environment{prod}, "staging", "staging", "", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env, create := initEnvironment(tc.envs, tc.requested)
			if env.Name != tc.wantName || env.ID != tc.wantID || create != tc.wantCreate {
				t.Fatalf("initEnvironment = (%+v, %v), quero (%s/%s, %v)", env, create, tc.wantName, tc.wantID, tc.wantCreate)
			}
		})
	}
}
