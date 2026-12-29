package v1alpha1

import (
	"reflect"
	"sort"
	"strings"
	"testing"
)

func TestFalconClusterGuardFalconAPI_JSONFields(t *testing.T) {
	var got []string
	for field := range reflect.TypeFor[FalconClusterGuardFalconAPI]().Fields() {
		name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
		got = append(got, name)
	}
	sort.Strings(got)
	want := []string{"cid", "cloud_region", "host_override"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("falcon_api JSON fields = %v, want %v", got, want)
	}
}

func TestFalconClusterGuardFalconSensor_JSONFields(t *testing.T) {
	var got []string
	for field := range reflect.TypeFor[FalconClusterGuardFalconSensor]().Fields() {
		name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
		got = append(got, name)
	}
	sort.Strings(got)
	want := []string{"apd", "aph", "app", "billing", "cid", "tags", "trace"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("falcon JSON fields = %v, want %v", got, want)
	}
}

// FalconClusterGuard is unreleased and reads credentials only from falconSecret, so no type in its spec may carry them.
func TestFalconClusterGuardSpecHasNoSecretFields(t *testing.T) {
	forbidden := map[string]bool{"client_id": true, "client_secret": true, "provisioning_token": true}
	seen := map[reflect.Type]bool{}
	var walk func(path string, typ reflect.Type)
	walk = func(path string, typ reflect.Type) {
		for typ.Kind() == reflect.Pointer || typ.Kind() == reflect.Slice || typ.Kind() == reflect.Array {
			typ = typ.Elem()
		}
		if typ.Kind() == reflect.Map {
			walk(path+"{}", typ.Elem())
			return
		}
		if typ.Kind() != reflect.Struct || typ.PkgPath() != apiPkgPath || seen[typ] {
			return
		}
		seen[typ] = true
		for field := range typ.Fields() {
			name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
			if field.Anonymous && name == "" {
				walk(path, field.Type)
				continue
			}
			if name == "" || name == "-" {
				continue
			}
			if forbidden[name] {
				t.Errorf("%s.%s is a secret field; FalconClusterGuard must take it from falconSecret", path, name)
			}
			walk(path+"."+name, field.Type)
		}
	}
	walk("spec", reflect.TypeFor[FalconClusterGuardSpec]())
}

var apiPkgPath = reflect.TypeFor[FalconClusterGuardSpec]().PkgPath()
