package scheduler_k3s

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/discovery"
)

// lateDiscovery lists a resource only after a number of calls
type lateDiscovery struct {
	discovery.DiscoveryInterface

	calls int
	err   error
	lists []*metav1.APIResourceList
	ready int
}

// ServerGroupsAndResources returns the resources once enough calls were made
func (d *lateDiscovery) ServerGroupsAndResources() ([]*metav1.APIGroup, []*metav1.APIResourceList, error) {
	d.calls++
	if d.calls < d.ready {
		return nil, nil, d.err
	}
	return nil, d.lists, d.err
}

// nginxProxyCRD returns a CRD with two served versions and one that is not
func nginxProxyCRD() []*unstructured.Unstructured {
	return []*unstructured.Unstructured{{Object: map[string]interface{}{
		"spec": map[string]interface{}{
			"group": "gateway.nginx.org",
			"names": map[string]interface{}{"kind": "NginxProxy"},
			"versions": []interface{}{
				map[string]interface{}{"name": "v1alpha1", "served": false},
				map[string]interface{}{"name": "v1alpha2", "served": true},
				map[string]interface{}{"name": "v1", "served": true},
			},
		},
	}}}
}

func TestCRDKinds(t *testing.T) {
	want := []string{"gateway.nginx.org/v1alpha2 NginxProxy", "gateway.nginx.org/v1 NginxProxy"}
	if got := crdKinds(nginxProxyCRD()); !reflect.DeepEqual(got, want) {
		t.Errorf("crdKinds() = %v, want %v", got, want)
	}
}

func TestWaitForServedCRDs(t *testing.T) {
	alpha := &metav1.APIResourceList{GroupVersion: "gateway.nginx.org/v1alpha2", APIResources: []metav1.APIResource{{Kind: "NginxProxy"}}}
	stable := &metav1.APIResourceList{GroupVersion: "gateway.nginx.org/v1", APIResources: []metav1.APIResource{{Kind: "NginxProxy"}}}

	t.Run("waits until every kind is listed, whatever other groups report", func(t *testing.T) {
		client := &lateDiscovery{ready: 3, lists: []*metav1.APIResourceList{alpha, stable}, err: errors.New("metrics.k8s.io is unavailable")}
		if err := waitForServedCRDs(context.Background(), client, nginxProxyCRD(), time.Millisecond, time.Second); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if client.calls != 3 {
			t.Errorf("calls = %d, want 3", client.calls)
		}
	})

	t.Run("names the kinds that are still missing", func(t *testing.T) {
		client := &lateDiscovery{lists: []*metav1.APIResourceList{alpha}}
		err := waitForServedCRDs(context.Background(), client, nginxProxyCRD(), time.Millisecond, 10*time.Millisecond)
		if err == nil || !strings.Contains(err.Error(), "does not serve gateway.nginx.org/v1 NginxProxy:") {
			t.Errorf("unexpected error: %v", err)
		}
	})
}

// TestHelmAgentResetDiscovery loads the kinds before a CRD is served and then
// invalidates the discovery client, as helm does while it installs a chart
func TestHelmAgentResetDiscovery(t *testing.T) {
	served := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var response interface{}
		switch r.URL.Path {
		case "/api":
			response = metav1.APIVersions{TypeMeta: metav1.TypeMeta{Kind: "APIVersions"}, Versions: []string{"v1"}}
		case "/api/v1":
			response = metav1.APIResourceList{TypeMeta: metav1.TypeMeta{Kind: "APIResourceList"}, GroupVersion: "v1", APIResources: []metav1.APIResource{{Name: "pods", Kind: "Pod"}}}
		case "/apis":
			groups := metav1.APIGroupList{TypeMeta: metav1.TypeMeta{Kind: "APIGroupList"}, Groups: []metav1.APIGroup{}}
			if served {
				version := metav1.GroupVersionForDiscovery{GroupVersion: "gateway.nginx.org/v1", Version: "v1"}
				groups.Groups = append(groups.Groups, metav1.APIGroup{Name: "gateway.nginx.org", Versions: []metav1.GroupVersionForDiscovery{version}, PreferredVersion: version})
			}
			response = groups
		case "/apis/gateway.nginx.org/v1":
			response = metav1.APIResourceList{TypeMeta: metav1.TypeMeta{Kind: "APIResourceList"}, GroupVersion: "gateway.nginx.org/v1", APIResources: []metav1.APIResource{{Name: "nginxproxies", Kind: "NginxProxy"}}}
		default:
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(response)
	}))
	defer server.Close()

	t.Setenv("KUBECACHEDIR", t.TempDir())
	setupIngressClassHost(t, true, "")
	kubeconfig := fmt.Sprintf(`{"apiVersion":"v1","kind":"Config","current-context":"test","clusters":[{"name":"test","cluster":{"server":%q}}],"contexts":[{"name":"test","context":{"cluster":"test"}}]}`, server.URL)
	if err := os.WriteFile(getComputedKubeconfigPath(), []byte(kubeconfig), 0o600); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	agent, err := NewHelmAgent("default", DevNullPrinter)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	mapper, err := agent.Configuration.RESTClientGetter.ToRESTMapper()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	client, err := agent.Configuration.RESTClientGetter.ToDiscoveryClient()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	kind := schema.GroupKind{Group: "gateway.nginx.org", Kind: "NginxProxy"}
	if _, err := mapper.RESTMapping(schema.GroupKind{Kind: "Pod"}, "v1"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	served = true
	client.Invalidate()
	if _, err := mapper.RESTMapping(kind, "v1"); err == nil {
		t.Fatalf("the mapper found a kind without a reset")
	}
	if err := agent.ResetDiscovery(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if _, err := mapper.RESTMapping(kind, "v1"); err != nil {
		t.Errorf("unexpected error: %v", err)
	}
}
