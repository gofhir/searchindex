package query

import (
	"fmt"
	"slices"
	"strings"

	"github.com/gofhir/searchindex"
)

// Compartimentos (plan 011a, D7; ADR-012).

type compartmentRequest struct {
	def searchindex.CompartmentDefinition
	id  string
}

// InCompartment pide los recursos del compartimento de C/id, donde C es el
// Code de def (R4 §3.1.1.2: `GET [base]/Patient/[id]/[type]`). Parse lee cada
// param de la fila del tipo consultado como un parámetro y deja en
// Query.Compartment la pertenencia, que Match combina con AND con los filtros.
//
// Precondición: Match no comprueba que el dueño C/id exista ni que quien busca
// pueda verlo. «The outcome of a compartment search is the same as the
// equivalent normal search … Whether the patient doesn't exist, or the user has
// no access to the patient, both these searches return an empty bundle» (R4
// §5.6.3.3, R5 §5.7.4.4): el núcleo lo comprueba antes de juzgar recursos.
// En R5 el propio C/id es del compartimento aunque su fila no tenga `{def}`
// (R5 §5.7.4.3, la raíz implícita). La pertenencia compara tipo e id: la
// versión de una referencia no importa.
//
// Contrato: el recurso que se juzga con Match es la versión actual. La
// pertenencia a un compartimento solo considera versiones actuales (R4
// §5.6.3.3), y la librería no puede saberlo desde el índice: quien llama pasa el
// índice de la versión actual (ADR-012).
func InCompartment(def searchindex.CompartmentDefinition, id string) ParseOption {
	return func(c *parseConfig) { c.compartment = &compartmentRequest{def: def, id: id} }
}

// validCompartmentID: la gramática de un id de FHIR (datatypes.html#id,
// [A-Za-z0-9\-\.]{1,64}). El id entra al valor de una referencia: uno con
// coma, barra vertical o barra invertida cambiaría su lectura.
func validCompartmentID(s string) bool {
	if len(s) < 1 || len(s) > 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '.') {
			return false
		}
	}
	return true
}

// compartment valida la petición contra la fila del tipo consultado (D7).
func (p *parser) compartment(req *compartmentRequest) (*Compartment, error) {
	// Parse se queda con su propia copia: Match lee de la definición (la
	// fila del propio C, para los enlazados) y cambiar el mapa de quien llamó
	// después de Parse no puede cambiar una consulta ya validada.
	def := req.def
	def.Params = make(map[string][]string, len(req.def.Params))
	for rt, row := range req.def.Params {
		def.Params[rt] = slices.Clone(row)
	}
	if def.URL == "" || def.Code == "" {
		return nil, fmt.Errorf("%w: the CompartmentDefinition has no url or code", ErrInvalidCompartment)
	}
	if !validCompartmentID(req.id) {
		return nil, fmt.Errorf("%w: %q is not a FHIR id", ErrInvalidCompartment, req.id)
	}
	row := def.Params[p.rt]
	root := matchRulesByFamily[p.fam].implicitRoot && p.rt == def.Code
	if len(row) == 0 && !root {
		return nil, fmt.Errorf("%w: %s has no param in %s", ErrNotInCompartment, p.rt, def.URL)
	}
	c := &Compartment{Def: def, ID: req.id, Self: root}
	value := def.Code + "/" + req.id
	for _, prm := range row {
		if prm == searchindex.CompartmentSelf {
			c.Self = true
			continue
		}
		if slices.ContainsFunc(strings.Split(prm, chainSeparator), func(seg string) bool { return strings.HasSuffix(seg, ":") }) {
			// `subject:` es un modificador vacío, no el param `subject`.
			return nil, fmt.Errorf("%w: param %q of %s has an empty modifier", ErrInvalidCompartment, prm, p.rt)
		}
		// Las ramas que no pueden llegar al tipo del compartimento se
		// descartan antes de leer el valor (rp.reach), no después.
		rp := *p
		rp.reach = def.Code
		f, unk, err := rp.param(-1, Param{Key: prm, Value: value})
		if err != nil {
			return nil, fmt.Errorf("%w: param %q of %s: %v", ErrInvalidCompartment, prm, p.rt, err)
		}
		if unk != nil {
			return nil, fmt.Errorf("%w: param %q of %s is not a parameter of %s", ErrInvalidCompartment, prm, p.rt, p.rt)
		}
		if hasLeafModifier(*f) {
			// `resource.param` es el nombre de un parámetro o parámetros
			// encadenados (compartmentdefinition.html): un modificador en el
			// último eslabón no es parte de la fila. El `:Type` de un
			// eslabón intermedio es parte de la sintaxis de la cadena.
			return nil, fmt.Errorf("%w: param %q of %s has a modifier", ErrInvalidCompartment, prm, p.rt)
		}
		// Las ramas que no pueden apuntar al tipo del compartimento ya se
		// podaron al parsear (parser.reach), antes de leer sus valores.
		c.Filters = append(c.Filters, *f)
	}
	if matchRulesByFamily[p.fam].linkedPatients && def.URL == searchindex.PatientCompartmentURL {
		// La regla de los enlazados busca por el param de la propia fila de C:
		// solo se puede si es un código de la referencia, no una cadena.
		for _, prm := range def.Params[def.Code] {
			if prm != searchindex.CompartmentSelf && strings.Contains(prm, chainSeparator) {
				return nil, fmt.Errorf("%w: the own row of %s has the chained param %q", ErrInvalidCompartment, def.Code, prm)
			}
		}
	}
	return c, nil
}

// hasLeafModifier dice si el último eslabón de alguna rama lleva un modificador.
func hasLeafModifier(f Filter) bool {
	if f.Chain != nil {
		return slices.ContainsFunc(f.Chain.Targets, func(t ChainTarget) bool { return hasLeafModifier(t.Next) })
	}
	return f.Modifier != ""
}
