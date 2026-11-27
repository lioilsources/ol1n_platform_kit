package flags

import (
	"context"
	"testing"
)

func TestDefaultsWithoutDatabase(t *testing.T) {
	s := New(nil, map[string]bool{"a.on": true, "b.off": false}, map[string]string{"a.on": "A"})
	ctx := context.Background()
	if !s.Enabled(ctx, "a.on") || s.Enabled(ctx, "b.off") || s.Enabled(ctx, "missing") {
		t.Fatal("defaults not applied")
	}
	list, err := s.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[0].Key != "a.on" || list[0].Description != "A" || list[0].Source != SourceDefault {
		t.Fatalf("list = %+v", list)
	}
	var nilStore *Store
	if nilStore.Enabled(ctx, "a.on") {
		t.Fatal("nil store must report off")
	}
}
