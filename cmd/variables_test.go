package cmd

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/upuai-cloud/cli/internal/api"
	"github.com/upuai-cloud/cli/internal/config"
)

// --secret é tri-estado no wire: ausente não manda o campo (a API preserva o que
// a variável já é), true marca, false desmarca. Mandar false por default
// desmascararia todo secret cujo valor fosse trocado sem repetir a flag.
func TestBuildVariableInputs_SecretOnTheWire(t *testing.T) {
	yes, no := true, false
	cases := []struct {
		name   string
		secret *bool
		want   string
	}{
		{"flag ausente omite o campo", nil, `{"key":"API_KEY","value":"v"}`},
		{"--secret marca", &yes, `{"key":"API_KEY","value":"v","isSecret":true}`},
		{"--secret=false desmarca", &no, `{"key":"API_KEY","value":"v","isSecret":false}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			vars, err := buildVariableInputs([]string{"API_KEY=v"}, "", tc.secret)
			if err != nil {
				t.Fatalf("buildVariableInputs: %v", err)
			}
			got, err := json.Marshal(vars[0])
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			if string(got) != tc.want {
				t.Errorf("payload = %s, want %s", got, tc.want)
			}
		})
	}
}

func TestBuildVariableInputs(t *testing.T) {
	yes := true
	vars, err := buildVariableInputs([]string{"A=1", "B=x=y"}, "RUNTIME", &yes)
	if err != nil {
		t.Fatalf("buildVariableInputs: %v", err)
	}
	if len(vars) != 2 || vars[0].Key != "A" || vars[1].Key != "B" || vars[1].Value != "x=y" {
		t.Fatalf("unexpected vars: %+v", vars)
	}
	for _, v := range vars {
		if v.Scope != "RUNTIME" || v.IsSecret == nil || !*v.IsSecret {
			t.Errorf("%s: scope/secret not applied to every variable: %+v", v.Key, v)
		}
	}

	for name, args := range map[string][]string{
		"sem =":           {"NOVALUE"},
		"chave duplicada": {"A=1", "A=2"},
	} {
		if _, err := buildVariableInputs(args, "", nil); err == nil {
			t.Errorf("%s: expected an error for %v", name, args)
		}
	}
}

func TestSetVariableMessage(t *testing.T) {
	yes, no := true, false
	cases := []struct {
		name string
		in   api.VariableInput
		want string
	}{
		{"simples", api.VariableInput{Key: "A"}, "Set A [service]"},
		{"scope both não aparece", api.VariableInput{Key: "A", Scope: "BOTH"}, "Set A [service]"},
		{"scope", api.VariableInput{Key: "A", Scope: "BUILD"}, "Set A (scope: build) [service]"},
		{"secret", api.VariableInput{Key: "A", IsSecret: &yes}, "Set A (secret) [service]"},
		{"desmarcado", api.VariableInput{Key: "A", IsSecret: &no}, "Set A (not secret) [service]"},
		{"secret e scope", api.VariableInput{Key: "A", IsSecret: &yes, Scope: "RUNTIME"}, "Set A (secret, scope: runtime) [service]"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := setVariableMessage(tc.in, "service"); got != tc.want {
				t.Errorf("setVariableMessage = %q, want %q", got, tc.want)
			}
		})
	}
}

// O valor de um secret nunca aparece no output do `set`.
func TestSetVariableMessage_NeverEchoesTheValue(t *testing.T) {
	yes := true
	msg := setVariableMessage(api.VariableInput{Key: "API_KEY", Value: "s3cr3t-value", IsSecret: &yes}, "service")
	if strings.Contains(msg, "s3cr3t-value") {
		t.Errorf("message leaks the value: %q", msg)
	}
}

// O aviso de "vale no próximo deploy" sugere um `upuai redeploy` que alcança o
// mesmo serviço e ambiente do comando de variáveis — sem -s/-e, quem o segue de
// fora do serviço linkado redeploya outro serviço.
func TestRedeployHint(t *testing.T) {
	cases := []struct {
		name, service, env, want string
	}{
		{"serviço linkado", "", "", "upuai redeploy"},
		{"serviço explícito", "worker", "", "upuai redeploy -s worker"},
		{"serviço e ambiente", "worker", "staging", "upuai redeploy -s worker -e staging"},
		{"só ambiente", "", "staging", "upuai redeploy -e staging"},
		{"valor com espaço vai entre aspas", "my worker", "", "upuai redeploy -s 'my worker'"},
		{"aspas simples escapadas", "it's", "", `upuai redeploy -s 'it'\''s'`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			prev := flagEnvironment
			t.Cleanup(func() { flagEnvironment = prev })
			flagEnvironment = tc.env

			if got := redeployHint(shellArg(tc.service)); got != tc.want {
				t.Errorf("redeployHint = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestShellArg(t *testing.T) {
	for in, want := range map[string]string{
		"":                          "",
		"api-prod_2.v1":             "api-prod_2.v1",
		"cmobddc1a000v01pinklg0qo9": "cmobddc1a000v01pinklg0qo9",
		"a;rm -rf":                  "'a;rm -rf'",
		"$(id)":                     "'$(id)'",
		"<service>":                 "'<service>'",
	} {
		if got := shellArg(in); got != want {
			t.Errorf("shellArg(%q) = %q, want %q", in, got, want)
		}
	}
}

// Com -p o aviso repete o projeto: sem ele, o redeploy cai no projeto do
// diretório (ou em nenhum), não no que o comando de variáveis alterou.
func TestRedeployHintKeepsTheProjectFlag(t *testing.T) {
	prevProject, prevEnv := flagProject, flagEnvironment
	t.Cleanup(func() { flagProject, flagEnvironment = prevProject, prevEnv })
	flagProject, flagEnvironment = "my app", "production"

	if got, want := redeployHint("api"), "upuai redeploy -p 'my app' -s api -e production"; got != want {
		t.Errorf("redeployHint = %q, want %q", got, want)
	}
}

// O -p/--project global chega a `variables` (antes o bool --project da camada
// de projeto o escondia: "unknown shorthand flag: 'p'"), e quem ainda escreve
// o bool antigo recebe a dica do nome novo em vez de um erro sem contexto.
func TestVariablesAcceptsTheProjectFlag(t *testing.T) {
	prevProject, prevLayer := flagProject, variablesProject
	t.Cleanup(func() { flagProject, variablesProject = prevProject, prevLayer })

	for _, sub := range []string{"list", "set", "delete"} {
		cmd, _, err := rootCmd.Find([]string{"variables", sub})
		if err != nil {
			t.Fatalf("Find(variables %s): %v", sub, err)
		}
		flagProject = ""
		if err := cmd.ParseFlags([]string{"-p", "my-app", "--project-level"}); err != nil {
			t.Fatalf("variables %s -p my-app --project-level: %v", sub, err)
		}
		if flagProject != "my-app" || !variablesProject {
			t.Fatalf("variables %s: flagProject=%q variablesProject=%v, quero my-app/true", sub, flagProject, variablesProject)
		}
		variablesProject = false

		// `vars delete --project KEY`: KEY vai para o -p e falta o argumento.
		if sub != "list" {
			flagProject = "KEY"
			if err := cmd.ValidateArgs(nil); err == nil || !strings.Contains(err.Error(), "--project-level") {
				t.Fatalf("variables %s --project KEY: erro %v sem a dica do --project-level", sub, err)
			}
		}

		err = cmd.ParseFlags([]string{"--project"})
		if err == nil {
			t.Fatalf("variables %s --project sem valor deveria falhar", sub)
		}
		if got := cmd.FlagErrorFunc()(cmd, err); !strings.Contains(got.Error(), "--project-level") {
			t.Fatalf("variables %s --project: erro %q sem a dica do --project-level", sub, got)
		}
	}
}

// `vars set --project KEY=VALUE` (o bool antigo) entrega KEY=VALUE ao -p. Sem
// projeto com esse nome, o erro aponta o --project-level; um projeto que se
// chame assim de verdade resolve para o ID e segue normalmente.
func TestVariablesOldProjectBoolGetsTheRenameHint(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/projects", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"content":[{"id":"proj-eq","name":"a=b"}]}`))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	t.Setenv("HOME", t.TempDir())
	t.Setenv("UPUAI_API_URL", srv.URL)
	t.Setenv(config.EnvTokenVar, "")
	if err := config.NewCredentialStore().Save(&config.Credentials{Token: "tok", ApiURL: srv.URL}); err != nil {
		t.Fatalf("seed credentials: %v", err)
	}
	linkDirectory(t, linkedConfig())
	prevLayer, prevShared := variablesProject, variablesShared
	t.Cleanup(func() { variablesProject, variablesShared = prevLayer, prevShared })
	variablesProject, variablesShared = false, false

	resetTarget := func(ref string) {
		flagProject = ref
		targetProjectDone, targetProjectID, targetProjectErr = false, "", nil
	}

	resetTarget("FOO=bar")
	if _, err := resolveVarTarget(); err == nil || !strings.Contains(err.Error(), "--project-level") {
		t.Fatalf("-p FOO=bar: erro %v, quero a dica do --project-level", err)
	}

	resetTarget("a=b")
	_, err := resolveVarTarget()
	if err != nil && strings.Contains(err.Error(), "--project-level") {
		t.Fatalf("-p a=b é um projeto de verdade e recebeu a dica: %v", err)
	}
}
