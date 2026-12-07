package research

import (
	"net/http"
	"testing"
)

// Every row must cover the address its adapter calls, or the transport would
// pace and cache the request under another row's rules.
func TestAPIRowsCoverTheirRequests(t *testing.T) {
	names := map[string]bool{}
	for _, row := range apiIndexes {
		t.Run(row.Name, func(t *testing.T) {
			if names[row.Name] {
				t.Fatal("duplicate row name")
			}
			names[row.Name] = true
			if row.Method != MethodAPI || row.search == nil || row.Description == "" || len(row.Endpoints) == 0 || row.Spacing <= 0 {
				t.Fatalf("incomplete row %+v", row)
			}
			var requested int
			client := &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
				requested++
				got, ok := indexFor(r.URL)
				if !ok || got.Name != row.Name {
					t.Errorf("%s is covered by row %q", r.URL, got.Name)
				}
				return response(r, 500, "text/plain", ""), nil
			})}
			if _, err := row.search(t.Context(), client, Search{Query: "probe"}, 1); err == nil || requested == 0 {
				t.Fatalf("adapter made %d requests and returned %v", requested, err)
			}
		})
	}
}
