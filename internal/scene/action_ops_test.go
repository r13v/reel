package scene

import (
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestActionOperationsCoverEveryField(t *testing.T) {
	typ := reflect.TypeFor[Action]()
	for i := range typ.NumField() {
		f := typ.Field(i)
		name, _, _ := strings.Cut(f.Tag.Get("yaml"), ",")
		if name == "hud" {
			continue
		}
		var a Action
		v := reflect.ValueOf(&a).Elem().Field(i)
		switch v.Kind() {
		case reflect.String:
			v.SetString("x")
		case reflect.Pointer:
			v.Set(reflect.New(f.Type.Elem()))
		case reflect.Slice:
			v.Set(reflect.MakeSlice(f.Type, 1, 1))
		default:
			t.Fatalf("field %s: unexpected kind %s", f.Name, v.Kind())
		}
		if got := actionOperations(a); !slices.Equal(got, []string{name}) {
			t.Errorf("field %s: actionOperations = %v, want [%s]", f.Name, got, name)
		}
	}
}
