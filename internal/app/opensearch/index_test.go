// The adapter against a real OpenSearch (ARGUS_TEST_OS_URL): core's index contract, and what the contract does not
// say: two vector sizes side by side and an index deleted under a running process.

package opensearch

import (
	"context"
	"crypto/rand"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/gstamatakis95/argus-core/ports/search"
	"github.com/gstamatakis95/argus-core/ports/search/searchtest"
)

// open makes an index with a prefix of its own and drops it when the test ends.
func open(t *testing.T) *Index {
	t.Helper()
	raw := os.Getenv("ARGUS_TEST_OS_URL")
	if raw == "" {
		t.Skip("ARGUS_TEST_OS_URL is not set")
	}
	x, err := Open(context.Background(), raw+"?prefix=test-"+strings.ToLower(rand.Text()[:10]))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := x.Drop(context.Background()); err != nil {
			t.Error(err)
		}
	})
	return x
}

// TestContract runs core's contract.
func TestContract(t *testing.T) {
	searchtest.Run(t, open(t))
}

// TestLanguages checks that words of any alphabet are found, with or without their accents and in either case.
// Fuzzy matching forgives one letter from the second on, so the names that need the folding are Γιώργος in capitals
// (two letters) and Έδεσσα (the first).
func TestLanguages(t *testing.T) {
	x, ctx, s := open(t), context.Background(), search.Scope{Tenant: "a", Namespace: "n"}
	var docs []search.Doc
	for _, name := range []string{"Αθήνα", "Θεσσαλονίκη", "Γιώργος Παπαδόπουλος", "Café Zürich", "Москва",
		"Έδεσσα"} {
		docs = append(docs, search.Doc{"id": name, "name": name, "status": "active"})
	}
	if err := x.Put(ctx, s, "entities", docs); err != nil {
		t.Fatal(err)
	}
	for text, name := range map[string]string{"Αθήνα": "Αθήνα", "αθηνα": "Αθήνα", "ΑΘΗΝΑ": "Αθήνα",
		"θεσσαλ": "Θεσσαλονίκη", "γιωργος": "Γιώργος Παπαδόπουλος", "ΠΑΠΑΔΟΠΟΥΛΟΣ": "Γιώργος Παπαδόπουλος",
		"cafe": "Café Zürich", "ZÜRICH": "Café Zürich", "Cafe\u0301": "Café Zürich", "москва": "Москва",
		"ΓΙΩΡΓΟΣ": "Γιώργος Παπαδόπουλος", "εδεσσα": "Έδεσσα"} {
		got, err := x.Rank(ctx, s, search.Query{Kind: "entities", Text: text, Size: 5})
		if err != nil || !slices.Equal(got.Lists["lexical"], []string{name}) {
			t.Errorf("%s finds %v %v, want %s", text, got.Lists["lexical"], err, name)
		}
	}
}

// TestTwoVectorSizes checks that tenants with different embedders share the indexes.
func TestTwoVectorSizes(t *testing.T) {
	x, ctx := open(t), context.Background()
	for i, s := range []search.Scope{{Tenant: "a", Namespace: "n"}, {Tenant: "b", Namespace: "n"}} {
		vec := make([]float32, 3+i)
		vec[0] = 1
		if got, err := x.Rank(ctx, s, search.Query{Kind: "facts", Vec: vec, Size: 5}); err != nil ||
			len(got.Lists["vector"]) != 0 {
			t.Fatalf("before any vector of that size: %v %v", got.Lists, err)
		}
		d := search.Doc{"id": "f", "text": "t", "live": true, "vector": vec}
		if err := x.Put(ctx, s, "facts", []search.Doc{d}); err != nil {
			t.Fatal(err)
		}
		got, err := x.Rank(ctx, s, search.Query{Kind: "facts", Vec: vec, Size: 5, Vectors: true})
		if err != nil || len(got.Lists["vector"]) != 1 || len(got.Docs["f"].Vector()) != 3+i {
			t.Fatalf("size %d: %v %v", 3+i, got, err)
		}
	}
}

// TestLostIndex checks that indexes deleted under a running process are made again, with their mapping.
func TestLostIndex(t *testing.T) {
	x, ctx, s := open(t), context.Background(), search.Scope{Tenant: "a", Namespace: "n"}
	if err := x.Keep(ctx, s, search.KnowledgeLayer, search.State{Cursor: "c"}); err != nil {
		t.Fatal(err)
	}
	other := &Index{c: x.c, prefix: x.prefix}
	if err := other.Drop(ctx); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := x.State(ctx, s, search.KnowledgeLayer); ok || err != nil {
		t.Fatalf("the state of a deleted index: %v %v", ok, err)
	}
	if err := x.Put(ctx, s, "facts", []search.Doc{{"id": "f", "text": "t", "live": true,
		"vector": []float32{1, 0}}}); err != nil {
		t.Fatal(err)
	}
	got, err := x.Rank(ctx, s, search.Query{Kind: "facts", Vec: []float32{1, 0}, Size: 5})
	if err != nil || len(got.Lists["vector"]) != 1 {
		t.Fatalf("after the loss: %v %v", got.Lists, err)
	}
}

// TestURL checks the accepted spellings.
func TestURL(t *testing.T) {
	c, prefix, err := parseURL(context.Background(), "opensearch+https://u:p@host:9200/?prefix=x")
	if err != nil || c.base != "https://host:9200" || prefix != "x" || c.user.Username() != "u" {
		t.Fatalf("%+v %q %v", c, prefix, err)
	}
	if _, _, err := parseURL(context.Background(), "postgres://host"); err == nil {
		t.Fatal("another engine is refused")
	}
}
