//go:build unix

package agentcli

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/sandrolain/sdt/internal/agentipc"
	"github.com/sandrolain/sdt/internal/delegation"
)

func TestProjectBrokersKeepTasksIsolatedAfterClientDisconnect(t *testing.T) {
	projects := []struct {
		root string
		task string
	}{
		{root: taskConfigReloadProject(t), task: "project-a-task"},
		{root: taskConfigReloadProject(t), task: "project-b-task"},
	}
	servers := make([]*http.Server, len(projects))
	serveErrors := make([]chan error, len(projects))
	disconnected := make(chan struct{})
	for i, project := range projects {
		store := delegation.NewOrchestrationStore(project.root)
		if err := store.Create(delegation.Task{ID: project.task, Role: "reviewer"}); err != nil {
			t.Fatal(err)
		}
		if err := store.Update(project.task, "worker_started", "Worker started", func(task *delegation.Task) error {
			task.Status = delegation.TaskRunning
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		listener, err := agentipc.Listen(project.root)
		if err != nil {
			t.Fatal(err)
		}
		api := newTaskAPI(project.root, store, delegation.ProcessIdentity{StartToken: fmt.Sprintf("project-%d", i)})
		servers[i] = &http.Server{Handler: http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
			if i == 0 && request.URL.Path == "/v1/test/hold" {
				writer.Header().Set("X-SDT-Protocol", fmt.Sprint(agentipc.ProtocolVersion))
				writer.WriteHeader(http.StatusOK)
				writer.(http.Flusher).Flush()
				<-request.Context().Done()
				close(disconnected)
				return
			}
			api.handler.ServeHTTP(writer, request)
		})}
		serveErrors[i] = make(chan error, 1)
		go func(server *http.Server, listener net.Listener, result chan<- error) {
			result <- server.Serve(listener)
		}(servers[i], listener, serveErrors[i])
		t.Cleanup(func() {
			_ = servers[i].Close()
			agentipc.Cleanup(listener)
			<-serveErrors[i]
		})
	}

	var group sync.WaitGroup
	for i, project := range projects {
		group.Add(1)
		go func(i int, project struct {
			root string
			task string
		}) {
			defer group.Done()
			snapshot := fetchProjectSnapshot(t, project.root)
			if len(snapshot.Tasks) != 1 || snapshot.Tasks[0].ID != project.task || snapshot.Tasks[0].Status != delegation.TaskRunning {
				t.Errorf("project %d snapshot = %+v", i, snapshot)
			}
		}(i, project)
	}
	group.Wait()

	// Cancel a held request for project A, then close that client transport.
	client, err := agentipc.Client(projects[0].root)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://sdtagent/v1/test/hold", nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("X-SDT-Protocol", fmt.Sprint(agentipc.ProtocolVersion))
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	_ = response.Body.Close()
	client.CloseIdleConnections()
	select {
	case <-disconnected:
	case <-time.After(2 * time.Second):
		t.Fatal("project A did not observe the client disconnect")
	}
	for i, project := range projects {
		snapshot := fetchProjectSnapshot(t, project.root)
		if len(snapshot.Tasks) != 1 || snapshot.Tasks[0].ID != project.task || snapshot.Tasks[0].Status != delegation.TaskRunning {
			t.Fatalf("project %d lost delegated task after a client disconnect: %+v", i, snapshot)
		}
	}
}

func fetchProjectSnapshot(t *testing.T, root string) delegation.TaskSnapshot {
	t.Helper()
	client, err := agentipc.Client(root)
	if err != nil {
		t.Fatal(err)
	}
	defer client.CloseIdleConnections()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://sdtagent/v1/snapshot", nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("X-SDT-Protocol", fmt.Sprint(agentipc.ProtocolVersion))
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK || response.Header.Get("X-SDT-Protocol") != fmt.Sprint(agentipc.ProtocolVersion) {
		t.Fatalf("snapshot response status/header = %d/%q", response.StatusCode, response.Header.Get("X-SDT-Protocol"))
	}
	var snapshot delegation.TaskSnapshot
	if err := json.NewDecoder(response.Body).Decode(&snapshot); err != nil {
		t.Fatal(err)
	}
	return snapshot
}
