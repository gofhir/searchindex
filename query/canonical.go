package query

// La versión de un canonical (plan 011b, D6; ADR-013): `url=X|v` sobre un
// recurso canónico y los parámetros de control del 011b (D8).

import (
	"fmt"
	"slices"

	"github.com/gofhir/searchindex"
	"github.com/gofhir/searchindex/query/escape"
)

// canonicalURL lee un `X|v` del parámetro url de un recurso canónico. applies
// es falso si el tipo no es canónico: el «|» es entonces parte del texto, como
// en cualquier otro uri (R4 §3.1.1.4.9). Si el tipo es canónico, el valor es
// `url=X` AND el parámetro de la versión (R4 references §2.3.0.5: «GET
// fhir/ValueSet?url=…&version=0.8»; «Servers SHOULD support version specific
// searching … by automatically detecting the presence of a |[version]»).
func (p *parser) canonicalURL(raw string) (v Value, vsp *searchindex.SearchParameter, applies bool, err error) {
	types, ok := searchindex.CanonicalResourceTypes(p.defs)
	if !ok {
		return Value{}, nil, false, fmt.Errorf("%w: the definitions do not say which resource types are canonical, so url|version cannot be read", ErrUnsupportedParameter)
	}
	if !slices.Contains(types, p.rt) {
		return Value{}, nil, false, nil
	}
	parts := escape.SplitPipe(raw, -1)
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return Value{}, nil, true, fmt.Errorf("%w: %q is not url|version", ErrInvalidValue, raw)
	}
	sp, found := p.find(searchindex.CanonicalVersionCode)
	if !found {
		return Value{}, nil, true, fmt.Errorf("%w: %s has no %s parameter, url|version cannot be searched", ErrUnsupportedParameter, p.rt, searchindex.CanonicalVersionCode)
	}
	if err := p.supported(sp); err != nil {
		return Value{}, nil, true, err
	}
	url, version := parts[0], parts[1]
	return Value{URI: &url, CanonicalVersion: &version}, &sp, true, nil
}

// control separa de los filtros los parámetros de control de la entrada
// (plan 011b, D8): _contained y _containedType se validan y quedan en la
// Query; los de presentación o de página, en Control, sin interpretar; los de
// _sort se lee en Query.Sort (fase B) y _include y _revinclude en
// Query.Includes (fase C1). handled es falso si no es un parámetro de control.
func (p *parser) control(q *Query, pos int, prm Param) (handled bool, err error) {
	code, mod, hasMod := cutKey(prm.Key)
	if !controlParameters[code] {
		return false, nil
	}
	switch {
	case code == paramInclude, code == paramRevInclude:
		return true, p.include(q, pos, prm)
	case code == paramSort:
		return true, p.sort(q, pos, prm)
	case code == paramContained, code == paramContainedType:
		if hasMod {
			return true, fmt.Errorf("%w: :%s on %s", ErrInvalidModifier, mod, code)
		}
	}
	switch code {
	case paramContained:
		if q.Contained != "" {
			return true, fmt.Errorf("%w: %s is repeated", ErrInvalidValue, code)
		}
		m := ContainedMode(prm.Value)
		if m != ContainedFalse && m != ContainedTrue && m != ContainedBoth {
			return true, fmt.Errorf("%w: %s=%q (false, true or both)", ErrInvalidValue, code, prm.Value)
		}
		q.Contained = m
	case paramContainedType:
		if q.ContainedType != "" {
			return true, fmt.Errorf("%w: %s is repeated", ErrInvalidValue, code)
		}
		k := ContainedKind(prm.Value)
		if k != ContainedKindContainer && k != ContainedKindContained {
			return true, fmt.Errorf("%w: %s=%q (container or contained)", ErrInvalidValue, code, prm.Value)
		}
		q.ContainedType = k
	default:
		q.Control = append(q.Control, prm)
	}
	return true, nil
}
