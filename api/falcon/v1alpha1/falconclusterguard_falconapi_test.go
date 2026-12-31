package v1alpha1

import (
	"reflect"
	"sort"
	"strings"
	"testing"
)

func jsonFields(typ reflect.Type) []string {
	var got []string
	for field := range typ.Fields() {
		name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
		got = append(got, name)
	}
	sort.Strings(got)
	return got
}

func TestFalconClusterGuardFalconAPI_JSONFields(t *testing.T) {
	want := []string{"cid", "client_id", "client_secret", "cloud_region", "host_override"}
	if got := jsonFields(reflect.TypeFor[FalconClusterGuardFalconAPI]()); !reflect.DeepEqual(got, want) {
		t.Errorf("falcon_api JSON fields = %v, want %v", got, want)
	}
}

func TestFalconClusterGuardFalconSensor_JSONFields(t *testing.T) {
	want := []string{"apd", "aph", "app", "billing", "cid", "provisioning_token", "tags", "trace"}
	if got := jsonFields(reflect.TypeFor[FalconClusterGuardFalconSensor]()); !reflect.DeepEqual(got, want) {
		t.Errorf("falcon JSON fields = %v, want %v", got, want)
	}
}
