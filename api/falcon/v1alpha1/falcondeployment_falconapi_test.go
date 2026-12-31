package v1alpha1

import (
	"reflect"
	"testing"
)

// The FalconDeployment passes its falcon_api to every component by pointer, so API must convert without copying, and
// the conversion is only sound while both types have the same fields in the same order.
func TestFalconDeploymentFalconAPI_MatchesFalconAPI(t *testing.T) {
	fd, api := reflect.TypeFor[FalconDeploymentFalconAPI](), reflect.TypeFor[FalconAPI]()
	if fd.NumField() != api.NumField() {
		t.Fatalf("FalconDeploymentFalconAPI has %d fields, FalconAPI has %d", fd.NumField(), api.NumField())
	}
	for i := range fd.NumField() {
		a, b := fd.Field(i), api.Field(i)
		if a.Name != b.Name || a.Type != b.Type || a.Tag.Get("json") != b.Tag.Get("json") {
			t.Errorf("field %d: %s %s %q, want %s %s %q", i, a.Name, a.Type, a.Tag.Get("json"), b.Name, b.Type, b.Tag.Get("json"))
		}
	}
}

func TestFalconDeploymentFalconAPI_APISharesMemory(t *testing.T) {
	var nilAPI *FalconDeploymentFalconAPI
	if nilAPI.API() != nil {
		t.Error("API() on nil should be nil")
	}

	fd := &FalconDeploymentFalconAPI{CloudRegion: "us-1"}
	fd.API().ClientId = "set-through-api"
	if fd.ClientId != "set-through-api" {
		t.Error("API() returned a copy; the components must share the FalconDeployment's falcon_api")
	}
}
