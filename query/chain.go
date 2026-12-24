package query

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

// Cadenas y _has (plan 011a, D2 y D3; ADR-012). Los dos son un solo parámetro
// de la entrada con un solo destino (D4 del 010), aunque tengan varios tipos y
// niveles: el resto de la clave se lee con el mismo parser contra el tipo
// destino.

// errNotForTarget marca que un _has no aplica al tipo que se consulta (su
// referencia no apunta a él). En la forma mixta de una cadena
// (`patient._has:Group:member:_id=102`) descarta ese destino; en cualquier
// otro lugar es un ErrInvalidValue.
var errNotForTarget = errors.New("query: the _has does not apply to this type")

// errNotReaching marca, en la fila de un compartimento, una rama cuyo último
// eslabón no puede apuntar al tipo del compartimento: se descarta sin leer su
// valor, que no es el de esa rama.
var errNotReaching = errors.New("query: the branch cannot reference the compartment type")

// child es el parser de otro tipo de recurso, con la misma versión y opciones.
func (p *parser) child(rt string) *parser {
	c := *p
	c.rt = rt
	c.sps = p.params(rt)
	return &c
}

// chain lee `ref[:Type].resto` (R4 §3.1.1.4.15, R5 §3.2.1.6.5). dot es la
// posición del primer separador de la clave.
func (p *parser) chain(pos int, prm Param, dot int) (*Filter, *Unknown, error) {
	head, rest := prm.Key[:dot], prm.Key[dot+len(chainSeparator):]
	code, typ, hasMod := strings.Cut(head, ":")
	if code == "" || rest == "" {
		return nil, nil, fmt.Errorf("%w: malformed chain %q", ErrInvalidValue, prm.Key)
	}
	if hasMod && typ == "" {
		return nil, nil, fmt.Errorf("%w: empty :Type in the chain %q", ErrInvalidModifier, prm.Key)
	}
	sp, unk, err := p.lookup(pos, prm, code, typ)
	if sp == nil {
		return nil, unk, err
	}
	if sp.Type != tReference {
		return nil, nil, fmt.Errorf("%w: %s is a %s parameter, only a reference can be chained", ErrInvalidValue, code, sp.Type)
	}
	if err := p.supported(*sp); err != nil {
		return nil, nil, err
	}
	if len(sp.Targets) == 0 {
		// Una referencia sin target no tiene tipo destino al que seguir.
		return nil, nil, fmt.Errorf("%w: %s declares no target type, it cannot be chained", ErrUnsupportedParameter, code)
	}
	candidates := sp.Targets
	if typ != "" {
		// En un eslabón intermedio solo vale :Type (D2); cualquier otro
		// modificador no es un destino de la referencia.
		if !slices.Contains(sp.Targets, typ) {
			return nil, nil, fmt.Errorf("%w: :%s is not a target type of %s", ErrInvalidModifier, typ, code)
		}
		candidates = []string{typ}
	}
	var targets []ChainTarget
	for _, t := range candidates {
		next, unk, err := p.child(t).param(pos, Param{Key: rest, Value: prm.Value})
		switch {
		case errors.Is(err, errNotReaching):
			continue // este destino no llega al tipo del compartimento
		case errors.Is(err, errNotForTarget):
			continue // la forma mixta: este destino no es referente del _has
		case err != nil:
			// Un error en cualquier destino es error del parámetro (D2).
			return nil, nil, fmt.Errorf("target %s: %w", t, err)
		case unk != nil:
			continue // este destino no define el código siguiente (D-3.3)
		}
		targets = append(targets, ChainTarget{ResourceType: t, Next: *next})
	}
	if len(targets) == 0 && p.reach != "" {
		// En la fila de un compartimento, una subcadena sin destino que llegue
		// al tipo del compartimento (porque ninguno lo refiere o porque no
		// define el código) es una rama podada, no un error: el eslabón padre
		// la descarta como a cualquier otra rama. Si ninguna rama llega, la
		// fila entera es ErrInvalidCompartment.
		return nil, nil, fmt.Errorf("%w: no target type of %s reaches the compartment type via %q", errNotReaching, code, rest)
	}
	if len(targets) == 0 {
		return nil, nil, fmt.Errorf("%w: no target type of %s defines %q", ErrInvalidValue, code, rest)
	}
	return &Filter{Pos: pos, Key: prm.Key, Code: code, Param: *sp, Modifier: typ, TypeModifier: typ != "",
		Chain: &Chain{Targets: targets}}, nil, nil
}

// has lee `_has:Type:param:resto` (R4 §3.1.1.4.16, R5 §3.2.1.6.6).
func (p *parser) has(pos int, prm Param) (*Filter, *Unknown, error) {
	parts := strings.SplitN(prm.Key, hasSeparator, 4)
	if len(parts) != 4 || parts[1] == "" || parts[2] == "" || parts[3] == "" {
		return nil, nil, fmt.Errorf("%w: malformed %s %q: want %s:Type:param:parameter", ErrInvalidValue, hasKeyword, prm.Key, hasKeyword)
	}
	typ, code, rest := parts[1], parts[2], parts[3]
	if len(p.params(typ)) == 0 {
		return nil, nil, fmt.Errorf("%w: %s: %q has no search parameters in this FHIR version", ErrInvalidValue, hasKeyword, typ)
	}
	sub := p.child(typ)
	ref, unk, err := sub.lookup(pos, prm, code, "")
	switch {
	case ref == nil && unk != nil:
		return nil, nil, fmt.Errorf("%w: %s: %s has no parameter %q", ErrInvalidValue, hasKeyword, typ, code)
	case ref == nil:
		return nil, nil, err
	case ref.Type != tReference:
		return nil, nil, fmt.Errorf("%w: %s: %s.%s is a %s parameter, not a reference", ErrInvalidValue, hasKeyword, typ, code, ref.Type)
	}
	if err := sub.supported(*ref); err != nil {
		return nil, nil, err
	}
	if len(ref.Targets) == 0 {
		return nil, nil, fmt.Errorf("%w: %s.%s declares no target type", ErrUnsupportedParameter, typ, code)
	}
	if !slices.Contains(ref.Targets, p.rt) {
		return nil, nil, fmt.Errorf("%w: %w: %s.%s does not reference %s", ErrInvalidValue, errNotForTarget, typ, code, p.rt)
	}
	next, unk, err := sub.param(pos, Param{Key: rest, Value: prm.Value})
	switch {
	case errors.Is(err, errNotForTarget):
		// Un _has dentro de un _has se valida contra el tipo de su recurso: aquí
		// no hay destinos que descartar.
		return nil, nil, fmt.Errorf("%w: %s: %v", ErrInvalidValue, hasKeyword, err)
	case err != nil:
		return nil, nil, err
	case unk != nil:
		return nil, nil, fmt.Errorf("%w: %s: %s has no parameter %q", ErrInvalidValue, hasKeyword, typ, unk.Code)
	}
	return &Filter{Pos: pos, Key: prm.Key, Code: hasKeyword,
		Has: &Has{ResourceType: typ, Param: *ref, Next: *next}}, nil, nil
}
