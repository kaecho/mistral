package probe

import (
	"testing"
)

func TestParseModelListSortsDeduplicatesAndDropsControlChars(t *testing.T) {
	t.Parallel()
	raw := []byte(`{"data":[{"id":"z-model"},{"id":"a-model","owned_by":"mistral"},{"id":"a-model"},{"id":"bad\nmodel"},{"id":""}]}`)
	got, err := ParseModelList(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].ID != "a-model" || got[1].ID != "z-model" {
		t.Fatalf("models = %#v", got)
	}
}
