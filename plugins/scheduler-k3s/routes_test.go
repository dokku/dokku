package scheduler_k3s

import (
	"reflect"
	"strings"
	"testing"
)

func TestWildcardRoutePriorities(t *testing.T) {
	routesFor := func(paths ...string) []GlobalRoute {
		routes := []GlobalRoute{}
		for _, path := range paths {
			routes = append(routes, GlobalRoute{Path: path})
		}
		return routes
	}

	deepChain := []string{}
	for depth := 0; depth < 9; depth++ {
		deepChain = append(deepChain, "/"+strings.Repeat("a/", depth))
	}

	cases := []struct {
		name   string
		routes []GlobalRoute
		want   []int
	}{
		{
			name:   "no routes",
			routes: nil,
			want:   []int{},
		},
		{
			name:   "one route",
			routes: routesFor("/api"),
			want:   []int{2},
		},
		{
			name:   "a prefix chain keeps chain order while unrelated paths stay lowest",
			routes: routesFor("/api/v1/users", "/api", "/admin", "/api/v1", "/static"),
			want:   []int{4, 2, 2, 3, 2},
		},
		{
			name:   "a chain more than seven deep shares the highest priority",
			routes: routesFor(deepChain...),
			want:   []int{2, 3, 4, 5, 6, 7, 8, 8, 8},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := wildcardRoutePriorities(tc.routes)
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("wildcardRoutePriorities() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestWildcardRoutePrioritiesStayBelowExactHostRules(t *testing.T) {
	if wildcardRouteMaxPriority >= len("Host(`a`)") {
		t.Fatalf("wildcard route priority %d is not below the shortest exact-host rule length %d", wildcardRouteMaxPriority, len("Host(`a`)"))
	}
}
