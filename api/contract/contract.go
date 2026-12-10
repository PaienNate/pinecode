// Package contract holds the wire types the web UI expects and the dispatcher
// that serves them.
//
// The types in schemas.go, ops_*.go and features.go are the authority: the web
// UI's TypeScript client is generated from the document this package serves
// (go run . --dump-openapi), so editing them is editing the contract. Everything
// here is the small adaptor between huma's typed handler signature and one flat
// dispatcher, so a feature can be implemented one operation at a time.
package contract

import (
	"context"
	"fmt"
	"reflect"

	"github.com/danielgtaylor/huma/v2"
)

// Handler serves an operation by its operation id (for example "session.get").
//
// Returning a nil output, nil error makes the dispatcher answer with the
// operation's zero value: the route exists and the body has the right shape, so
// the UI keeps working while the feature is unimplemented.
type Handler func(ctx context.Context, opID string, in any) (any, error)

// wrap adapts the dispatcher to the typed handler huma registers.
func wrap[I, O any](opID string, h Handler) func(context.Context, *I) (*O, error) {
	return func(ctx context.Context, in *I) (*O, error) {
		var zero O
		if h == nil {
			fillStream(&zero)
			Normalize(&zero)
			return &zero, nil
		}

		out, err := h(ctx, opID, in)
		if err != nil {
			return nil, err
		}
		if out == nil {
			fillStream(&zero)
			Normalize(&zero)
			return &zero, nil
		}

		typed, ok := out.(*O)
		if !ok {
			return nil, huma.Error500InternalServerError(fmt.Sprintf(
				"%s: handler returned %T, expected %T", opID, out, &zero))
		}
		Normalize(typed)
		return typed, nil
	}
}

// bodyFuncType is how huma streams a response: a Body field of func(huma.Context).
var bodyFuncType = reflect.TypeOf(func(huma.Context) {})

// fillStream gives an unimplemented streaming operation an empty writer.
//
// huma calls Body to produce the response, so a nil one would panic. An empty
// stream is the honest answer for an operation that is not implemented yet: the
// status is right and the client sees a closed stream instead of a crash.
func fillStream(v any) {
	rv := reflect.ValueOf(v)
	if rv.Kind() != reflect.Pointer || rv.IsNil() {
		return
	}
	elem := rv.Elem()
	if elem.Kind() != reflect.Struct {
		return
	}
	body := elem.FieldByName("Body")
	if !body.IsValid() || !body.CanSet() || body.Kind() != reflect.Func || body.Type() != bodyFuncType {
		return
	}
	if body.IsNil() {
		body.Set(reflect.MakeFunc(bodyFuncType, func([]reflect.Value) []reflect.Value { return nil }))
	}
}

// Normalize replaces nil slices and maps reachable from v with empty ones.
//
// The frontend iterates collection fields directly, so a nil slice marshals to
// null and breaks rendering. Emptying them here keeps every unimplemented or
// partly implemented response renderable without special cases on the client.
func Normalize(v any) {
	normalizeValue(reflect.ValueOf(v), 0)
}

const maxNormalizeDepth = 12

func normalizeValue(rv reflect.Value, depth int) {
	if !rv.IsValid() || depth > maxNormalizeDepth {
		return
	}

	switch rv.Kind() {
	case reflect.Pointer:
		if rv.IsNil() {
			return
		}
		normalizeValue(rv.Elem(), depth+1)
	case reflect.Interface:
		if rv.IsNil() {
			return
		}
		normalizeValue(rv.Elem(), depth+1)
	case reflect.Slice:
		if rv.IsNil() && rv.CanSet() {
			rv.Set(reflect.MakeSlice(rv.Type(), 0, 0))
			return
		}
		for i := range rv.Len() {
			normalizeValue(rv.Index(i), depth+1)
		}
	case reflect.Map:
		if rv.IsNil() && rv.CanSet() {
			rv.Set(reflect.MakeMap(rv.Type()))
			return
		}
		for _, key := range rv.MapKeys() {
			value := rv.MapIndex(key)
			if !value.IsValid() || !value.CanInterface() {
				continue
			}
			// Map values are not addressable; normalise a copy and store it back.
			copied := reflect.New(value.Type()).Elem()
			copied.Set(value)
			normalizeValue(copied, depth+1)
			rv.SetMapIndex(key, copied)
		}
	case reflect.Struct:
		// Types such as time.Time marshal themselves; walking them would be noise.
		if rv.Type().PkgPath() != "" && rv.NumField() == 0 {
			return
		}
		for i := range rv.NumField() {
			field := rv.Field(i)
			if !field.CanSet() {
				continue
			}
			normalizeValue(field, depth+1)
		}
	default:
		// Other kinds have no nil container to normalize.
	}
}
