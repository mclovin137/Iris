package consulta

import (
	"maps"
	"slices"
)

func ordenados[V any](m map[string]V) []string { return slices.Sorted(maps.Keys(m)) }
