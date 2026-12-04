package api

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/upuai-cloud/cli/internal/config"
)

// A lista de projetos vem inteira: a CLI resolve `-p <nome>` sobre ela, então
// um projeto além da 1ª página seria "não encontrado". A API só pagina quando
// recebe `size`; a CLI não pode mandá-lo.
func TestListProjectsAsksForTheWholeList(t *testing.T) {
	const total = 130
	var gotQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.RawQuery
		items := make([]string, total)
		for i := range items {
			items[i] = fmt.Sprintf(`{"id":"p%d","name":"proj-%d"}`, i, i)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"content":[%s],"totalElements":%d,"totalPages":1,"number":1,"size":%d,"first":true,"last":true}`,
			strings.Join(items, ","), total, total)
	}))
	t.Cleanup(srv.Close)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("UPUAI_API_URL", srv.URL)
	t.Setenv(config.EnvTokenVar, "upua_ci_token")

	projects, err := NewClient().ListProjects()
	if err != nil {
		t.Fatal(err)
	}
	if gotQuery != "" {
		t.Fatalf("query = %q; sem `size` a API devolve todos, com ele pagina", gotQuery)
	}
	if len(projects) != total || projects[total-1].Name != "proj-129" {
		t.Fatalf("got %d projetos, quero %d", len(projects), total)
	}
}
