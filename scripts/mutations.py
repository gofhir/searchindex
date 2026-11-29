#!/usr/bin/env python3
# Corre las mutaciones de los oráculos (carta §10, «Los oráculos se prueban con
# mutaciones»; plan 001b §8): cada una inyecta un defecto en una copia del repo
# y comprueba qué suites fallan, con y sin los dorados (modo «solo oráculos»,
# SEARCHINDEX_SKIP_GOLDEN). Escribe docs/evidence/<fecha>-<hora>-mutations.md
# y termina con error si alguna mutación no la detecta ningún oráculo.
#
# Una mutación ya detectada no se vuelve a correr si no cambió nada de lo que
# la puede afectar (su clave, ver mutation_key); el reporte marca esas filas.
# MUTATION_FRESH=1 ignora la caché (cierre de un incremento).
#
# Uso: python3 -I scripts/mutations.py [prefijo ...]   (p. ej. E1 G4)
import concurrent.futures, datetime, glob, hashlib, json, os, queue, re, shutil, subprocess, sys, tempfile

R = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
D = 'definitions/conflicts.go'
UNIQUE = '''func uniqueNearest(cands []resolvedCandidate) int {
	near, idx, n := cands[0].level, 0, 0
	for i, c := range cands {
		if c.level < near {
			near = c.level
		}
		_ = i
	}
	for i, c := range cands {
		if c.level == near {
			idx = i
			n++
		}
	}
	if n == 1 {
		return idx
	}
	return -1
}
'''
muts = {
 "E1-extractor-drops-where": [("extractor.go", '"errors"', '"errors"\n\t"regexp"'),
   ("extractor.go", 'expr, err := x.cache.Get(sp.Expression)', 'expr, err := x.cache.Get(regexp.MustCompile(`\\.where\\(([^()]|\\([^()]*\\))*\\)`).ReplaceAllString(sp.Expression, ""))')],
 "E2-loses-second-coding": [("adr001.go", 'if coding, ok := c.(*types.ObjectValue); ok && addCoding(coding, text, kind, add) == produced {\n\t\t\tresult = produced\n\t\t}', 'if coding, ok := c.(*types.ObjectValue); ok && addCoding(coding, text, kind, add) == produced {\n\t\t\tresult = produced\n\t\t\tbreak\n\t\t}')],
 "E3-tokens-to-another-param": [("extractor.go", '\t\ttoken:     func(t Token) { res.Index.addToken(sp.Code, t) },', '\t\ttoken:     func(t Token) { res.Index.addToken(sp.Code+"-x", t) },')],
 "E4-parse-corrupts-id": [("reference.go", 'r.Kind, r.Type, r.ID, r.Version = KindRelative, t, id, v', 'r.Kind, r.Type, r.ID, r.Version = KindRelative, t, id+"X", v')],
 "E5-code-takes-display": [("adr001.go", 'add(Token{System: system, Code: code, Display: display, Text: text, Kind: kind})', '_ = code\n\tadd(Token{System: system, Code: display, Display: display, Text: text, Kind: kind})')],
 "E6-drops-cc-text": [("adr001.go", 'if coding, ok := c.(*types.ObjectValue); ok && addCoding(coding, text, kind, add) == produced {', 'if coding, ok := c.(*types.ObjectValue); ok && addCoding(coding, "", kind, add) == produced {')],
 "E7-type-forced-patient": [("adr001.go", '	r.IdentifierSystem, r.IdentifierValue = system, value\n\tadd(r)', '	r.IdentifierSystem, r.IdentifierValue = system, value\n\tif r.Type != "" {\n\t\tr.Type = "Patient"\n\t}\n\tadd(r)')],
 "E8-identifier-code-takes-system": [("adr001.go", 'tok := Token{System: system, Code: value, Kind: t}', '_ = value\n\t\t\ttok := Token{System: system, Code: system, Kind: t}')],
 "E9-extra-token-from-version": [("adr001.go", '	display, _ := c.ReadString("display")\n', '	display, _ := c.ReadString("display")\n\tif v, ok := c.ReadString("version"); ok {\n\t\tadd(Token{Code: v, Kind: kind})\n\t}\n')],
 "E11-drops-identifier-type-text": [("adr001.go", 'tok.Text, _ = typ.ReadString("text")', 'tok.Text = ""')],
 "E12-reference-id-corrupted": [("adr001.go", '	r.IdentifierSystem, r.IdentifierValue = system, value\n\tadd(r)', '	r.IdentifierSystem, r.IdentifierValue = system, value\n\tif r.ID != "" {\n\t\tr.ID += "X"\n\t}\n\tadd(r)')],
 "E13-identifier-system-value-swap": [("adr001.go", 'tok := Token{System: system, Code: value, Kind: t}', 'tok := Token{System: value, Code: system, Kind: t}')],
 "E14-contactpoint-no-token": [("adr001.go", '			if value, ok := val.ReadString("value"); ok {\n\t\t\t\tadd(Token{Code: value, Kind: t})', '			if value, ok := val.ReadString("value"); ok && false {\n\t\t\t\tadd(Token{Code: value, Kind: t})')],
 "G1-gen-skips-string-leaves": [("internal/gen/build.go", 'func (b *builder) leaf(loc, typ string, v any, fromBinding bool) {', 'func (b *builder) leaf(loc, typ string, v any, fromBinding bool) {\n\tif typ == "string" {\n\t\treturn\n\t}')],
 "G2-gen-wrong-location": [("internal/gen/build.go", 'b.nodes = append(b.nodes, Node{Location: loc,', 'b.nodes = append(b.nodes, Node{Location: loc + ".x",')],
 "G3-gen-first-code-only": [("internal/gen/valueset.go", '	if len(out) > maxListItems {\n\t\tout = out[:maxListItems]\n\t}\n\treturn out', '	if len(out) > 1 {\n\t\tout = out[:1]\n\t}\n\treturn out')],
 "G4-gen-constant-hash": [("internal/gen/catalog.go", '	return fmt.Sprintf("%08x", h.Sum32())', '	return "00000000"')],
 "G5-gen-no-forms-variant": [("internal/gen/build.go", '\tout = append(out, lists, forms, edges)\n', '\t_ = forms\n\tout = append(out, lists, edges)\n')],
 "N1-identifier-system-from-type": [("adr001.go", '			add(tok)\n\t\t\treturn produced', '			if len(tok.Types) > 0 {\n\t\t\t\ttok.System = tok.Types[0].System\n\t\t\t}\n\t\t\tadd(tok)\n\t\t\treturn produced')],
 "N2-identifier-code-from-type": [("adr001.go", '			add(tok)\n\t\t\treturn produced', '			if len(tok.Types) > 0 {\n\t\t\t\ttok.Code = tok.Types[0].Code\n\t\t\t}\n\t\t\tadd(tok)\n\t\t\treturn produced')],
 "N3-string-includes-code-children": [("adr001.go", 'if x.model.TypeOf(path+"."+name) != typeString {', 'if t := x.model.TypeOf(path + "." + name); t != typeString && t != "code" {')],
 "N4-canonical-keeps-version": [("adr001.go", 'url, version, _ := strings.Cut(val.Value(), "|")', 'url, version := val.Value(), ""\n\t\t\t_ = strings.Cut')],
 "N5-absolute-as-relative": [("reference.go", '		if t, id, v, ok := typedTail(segs[1:], isResource); ok {\n\t\t\tr.Type, r.ID, r.Version = t, id, v', '		if t, id, v, ok := typedTail(segs[1:], isResource); ok {\n\t\t\tr.Kind = KindRelative\n\t\t\tr.Type, r.ID, r.Version = t, id, v')],
 "N9-gen-everything-from-binding": [("internal/gen/build.go", 'Value: fmt.Sprint(v), FromBinding: fromBinding, Edge: b.edge, EdgeAt: b.edgeAt})\n}', 'Value: fmt.Sprint(v), FromBinding: true, Edge: b.edge, EdgeAt: b.edgeAt})\n}')],
 "N10-gen-constant-bound-system": [("internal/gen/catalog.go", 'func systemFor(loc string) string { return placeholderSystem + "." + pathNumber(loc) }', 'func systemFor(loc string) string { return placeholderSystem }'),
   ("internal/gen/build.go", '		b.leaf(codingLoc+"."+keySystem, typeURI, system, false)', '		b.leaf(codingLoc+"."+keySystem, typeURI, system, true)')],
 "P1-cc-code-from-next-coding": [("adr001.go", '\tresult := empty\n\tfor _, c := range cc.GetCollection("coding") {', '\tresult := empty\n\tvar buf []Token\n\tinner := add\n\tadd = func(t Token) { buf = append(buf, t) }\n\tdefer func() {\n\t\tvals := make([]string, len(buf))\n\t\tfor i := range buf {\n\t\t\tvals[i] = buf[(i+1)%len(buf)].Code\n\t\t}\n\t\tfor i := range buf {\n\t\t\tbuf[i].Code = vals[i]\n\t\t\tinner(buf[i])\n\t\t}\n\t}()\n\tfor _, c := range cc.GetCollection("coding") {')],
 "P2-string-first-value-per-child": [("adr001.go", '					add(String{Exact: s.Value(), Normalized: NormalizeString(s.Value())})\n\t\t\t\t\tresult = produced', '					add(String{Exact: s.Value(), Normalized: NormalizeString(s.Value())})\n\t\t\t\t\tresult = produced\n\t\t\t\t\tbreak')],
 "P3-cc-display-from-next-coding": [("adr001.go", '\tresult := empty\n\tfor _, c := range cc.GetCollection("coding") {', '\tresult := empty\n\tvar buf []Token\n\tinner := add\n\tadd = func(t Token) { buf = append(buf, t) }\n\tdefer func() {\n\t\tvals := make([]string, len(buf))\n\t\tfor i := range buf {\n\t\t\tvals[i] = buf[(i+1)%len(buf)].Display\n\t\t}\n\t\tfor i := range buf {\n\t\t\tbuf[i].Display = vals[i]\n\t\t\tinner(buf[i])\n\t\t}\n\t}()\n\tfor _, c := range cc.GetCollection("coding") {')],
 "P4-gen-no-second-coding": [("internal/gen/build.go", '		codings = append(codings, b.secondCoding(e, loc, i))', '		_ = b.secondCoding')],
 "P5-duplicate-token-per-coding": [("adr001.go", '	add(Token{System: system, Code: code, Display: display, Text: text, Kind: kind})\n\treturn produced', '	add(Token{System: system, Code: code, Display: display, Text: text, Kind: kind})\n\tadd(Token{System: system, Code: code, Display: display, Text: text, Kind: kind})\n\treturn produced')],
 "U1-contactpoint-unsupported": [("adr001.go", '			if value, ok := val.ReadString("value"); ok {\n\t\t\t\tadd(Token{Code: value, Kind: t})\n\t\t\t\treturn produced\n\t\t\t}\n\t\t\treturn empty', '			return unsupported')],
 "X1-identifier-keeps-empty-types": [("adr001.go", 'if s != "" || code != "" {', 'if true {')],
 "X2-primitive-token-kind-string": [("adr001.go", 'add(Token{Code: val.Value(), Kind: kind(t)})', 'add(Token{Code: val.Value(), Kind: "string"})')],
 "X3-identifier-loses-types": [("adr001.go", 'tok.Types = append(tok.Types, TokenType{System: s, Code: code})', '_, _ = s, code')],
 "X4-identifier-types-reversed": [("adr001.go", '			add(tok)\n\t\t\treturn produced', '			for i, j := 0, len(tok.Types)-1; i < j; i, j = i+1, j-1 {\n\t\t\t\ttok.Types[i], tok.Types[j] = tok.Types[j], tok.Types[i]\n\t\t\t}\n\t\t\tadd(tok)\n\t\t\treturn produced')],
 "X6-cc-empty-token-without-text": [("adr001.go", 'if result == empty && text != "" {', 'if result == empty {')],
 "X7-logical-loses-type": [("adr001.go", 'r.Kind != KindContained && r.Kind != KindUnknown {', 'r.Kind != KindContained && r.Kind != KindUnknown && r.Kind != KindLogical {')],
 "X8-urn-ignores-type": [("adr001.go", 'r.Kind != KindContained && r.Kind != KindUnknown {', 'r.Kind != KindContained && r.Kind != KindUnknown && r.Kind != KindURN {')],
 "X9-gen-no-edges-variant": [("internal/gen/build.go", '\tout = append(out, lists, forms, edges)\n', '\t_ = edges\n\tout = append(out, lists, forms)\n')],
 "X10-gen-declared-equals-code": [("internal/gen/build.go", '	declared := t.declared\n', '	declared := t.Code\n')],
 "X11-coding-system-only-dropped": [("adr001.go", 'if !hasSystem && !hasCode && display == "" {', '_ = hasSystem\n\tif !hasCode && display == "" {')],
 "X12-literal-drops-identifier": [("adr001.go", '	r.IdentifierSystem, r.IdentifierValue = system, value\n\tadd(r)', '	if !hasLiteral {\n\t\tr.IdentifierSystem, r.IdentifierValue = system, value\n\t}\n\tadd(r)')],
 "X13-canonical-version-kept": [("adr001.go", 'add(Reference{Kind: KindCanonical, URL: url, Version: version})', '_ = url\n\t\t\tadd(Reference{Kind: KindCanonical, URL: val.Value(), Version: version})')],
 "X14-contactpoint-kind-code": [("adr001.go", '				add(Token{Code: value, Kind: t})\n\t\t\t\treturn produced\n\t\t\t}\n\t\t\treturn empty', '				add(Token{Code: value, Kind: "code"})\n\t\t\t\treturn produced\n\t\t\t}\n\t\t\treturn empty')],
 "X15-gen-no-contactpoint-edge": [("internal/gen/build.go", 'case b.v.edges && code == typeContactPoint:', 'case false && code == typeContactPoint:')],
 "X16-gen-no-reference-edge": [("internal/gen/build.go", '	if b.v.edges {\n\t\tdefer func() { b.edge, b.edgeAt = "", "" }()\n\t\tb.edgeAt = loc\n\t\tb.refIndex++', '	if false {\n\t\tdefer func() { b.edge, b.edgeAt = "", "" }()\n\t\tb.edgeAt = loc\n\t\tb.refIndex++')],
 "X17-display-only-coding-dropped": [("adr001.go", 'if !hasSystem && !hasCode && display == "" {', 'if !hasSystem && !hasCode {')],
 "X18-identifier-type-text-from-coding-display": [("adr001.go", 'tok.Text, _ = typ.ReadString("text")', 'tok.Text, _ = typ.ReadString("text")\n\t\t\t\tif tok.Text == "" {\n\t\t\t\t\ttok.Text = "x"\n\t\t\t\t}')],
 "X19-extra-warning-on-empty-identifier": [("adr001.go", '			if !hasSystem && !hasValue && tok.Text == "" {\n\t\t\t\treturn empty', '			if !hasSystem && !hasValue && tok.Text == "" {\n\t\t\t\tadd(Token{Kind: t})\n\t\t\t\treturn empty')],
 "Y1-gen-concept-notext-keeps-text": [("internal/gen/build.go", 'b.edge, withText = EdgeConceptNoText, false', 'b.edge = EdgeConceptNoText')],
 "Y2-gen-identifier-edge2-gets-typetext": [("internal/gen/build.go", '		return map[string]any{keySystem: sys, keyValue: val, keyType: map[string]any{keyCoding: []any{map[string]any{keyVersion: version}}}}, true', '		tt := "gen " + pathHash(loc) + " edge2"\n\t\tb.leaf(loc+"."+keyType+"."+keyText, typeString, tt, false)\n\t\treturn map[string]any{keySystem: sys, keyValue: val, keyType: map[string]any{keyText: tt, keyCoding: []any{map[string]any{keyVersion: version}}}}, true')],
 "Y3-gen-urn-edge-without-type": [("internal/gen/build.go", '		r[keyType] = target\n\t\tb.leaf(loc+"."+keyType, typeURI, target, true)\n\t\tb.leaf(loc+"."+keyReference, typeString, ref, false)', '		if b.edge == EdgeReferenceAll {\n\t\t\tr[keyType] = target\n\t\t\tb.leaf(loc+"."+keyType, typeURI, target, true)\n\t\t}\n\t\tb.leaf(loc+"."+keyReference, typeString, ref, false)')],
 "Y4-no-empty-warning-for-token": [("extractor.go", '		case empty:\n', '		case empty:\n\t\t\tif sp.Type == paramToken {\n\t\t\t\tbreak\n\t\t\t}\n')],
 "Y5-duplicate-empty-warning": [("extractor.go", '\t\t\twarn("a value of type "+v.Type()+" produced no entries", rawValue(v))\n', '\t\t\twarn("a value of type "+v.Type()+" produced no entries", rawValue(v))\n\t\t\tres.Warnings = append(res.Warnings, res.Warnings[len(res.Warnings)-1])\n')],
 "Y7-urn-gets-id": [("adr001.go", '	r.IdentifierSystem, r.IdentifierValue = system, value\n\tadd(r)', '	if r.Kind == KindURN {\n\t\tr.ID = "x"\n\t}\n\tr.IdentifierSystem, r.IdentifierValue = system, value\n\tadd(r)')],
 "Y10-concept-empty-silenced": [("adr001.go", '\tif result == empty && text != "" {', '\tif result == empty && text == "" && len(cc.GetCollection("coding")) > 0 {\n\t\tresult = produced\n\t}\n\tif result == empty && text != "" {')],
 "Y11-identifier-empty-silenced": [("adr001.go", '			if !hasSystem && !hasValue && tok.Text == "" {\n\t\t\t\treturn empty', '			if !hasSystem && !hasValue && tok.Text == "" {\n\t\t\t\treturn produced')],
 "Y12-contactpoint-empty-silenced": [("adr001.go", '				add(Token{Code: value, Kind: t})\n\t\t\t\treturn produced\n\t\t\t}\n\t\t\treturn empty', '				add(Token{Code: value, Kind: t})\n\t\t\t\treturn produced\n\t\t\t}\n\t\t\treturn produced')],
 "Y13-coding-version-only-silenced": [("adr001.go", '	if !hasSystem && !hasCode && display == "" {\n\t\treturn empty', '	if !hasSystem && !hasCode && display == "" {\n\t\tif text == "" && kind == typeCoding {\n\t\t\treturn produced\n\t\t}\n\t\treturn empty')],
 "Z1-Y1plusX6": [("internal/gen/build.go", 'b.edge, withText = EdgeConceptNoText, false', 'b.edge = EdgeConceptNoText'), ("adr001.go", 'if result == empty && text != "" {', 'if result == empty {')],
 "Z2-Y3plusX8": [("internal/gen/build.go", '		r[keyType] = target\n\t\tb.leaf(loc+"."+keyType, typeURI, target, true)\n\t\tb.leaf(loc+"."+keyReference, typeString, ref, false)', '		if b.edge == EdgeReferenceAll {\n\t\t\tr[keyType] = target\n\t\t\tb.leaf(loc+"."+keyType, typeURI, target, true)\n\t\t}\n\t\tb.leaf(loc+"."+keyReference, typeString, ref, false)'), ("adr001.go", 'r.Kind != KindContained && r.Kind != KindUnknown {', 'r.Kind != KindContained && r.Kind != KindUnknown && r.Kind != KindURN {')],
 "H1-read-accepts-unknown-severity": [("internal/hl7/hl7.go", 'return nil, nil, fmt.Errorf("%s: %s: unknown issue severity %q", path, file, i.Severity)', 'continue')],
 "H2-read-accepts-other-entry": [("internal/hl7/hl7.go", 'if e.Resource.ResourceType != "OperationOutcome" {', 'if false {')],
 "H3-exception-keeps-verdict": [("internal/hl7/judge.go", '	case exception != "":', '	case false:')],
 "H4-divergence-suppresses-error": [("internal/hl7/judge.go", '	case unexplained > 0:', '	case unexplained > 0 && !j.Incomplete:')],
 "H5-unanchored-pattern": [("internal/hl7/judge.go", 'case !strings.HasPrefix(d.Pattern, "^") || !strings.HasSuffix(d.Pattern, "$"):', 'case (!strings.HasPrefix(d.Pattern, "^") || !strings.HasSuffix(d.Pattern, "$")) && false:')],
 "H6-header-not-compared": [("internal/hl7/stale.go", 'if h.Jar != want.Jar || h.Env != want.Env || h.FHIRVersion != want.FHIRVersion || h.Policy != want.Policy || h.Protocol != want.Protocol {', 'if h.Policy != want.Policy || h.Protocol != want.Protocol {')],
 "H7-prune-ignored": [("internal/hl7/stale.go", 'out = append(out, k+" (no longer generated)")', '_ = k')],
 "H8-unpinned-package-accepted": [("internal/hl7/env.go", 'return fmt.Errorf("validator_cli loaded %s, which is not pinned", id)', 'continue')],
 "H9-sha-not-verified": [("internal/hl7/env.go", '		if sum != p.SHA256 {', '		if sum != p.SHA256 && false {')],
 "H10-versions-disagree-accepted": [("internal/hl7/core.go", '} else if len(m.VersionList) > 0 && !slices.Equal(vs, m.VersionList) {', '} else if len(m.VersionList) > 0 && !slices.Equal(vs, m.VersionList) && false {')],
 "H11-lines-skip-missing-outcome": [("internal/hl7/stale.go", 'if exc == "" && !o.Covered[f] {', 'if exc == "" && !o.Covered[f] && false {')],
 "H12-divergence-identity-merged": [("internal/hl7/stale.go", 'id = divergencePrefix + id', '_ = id')],
 "H13-verdict-file-unsorted-accepted": [("internal/hl7/verdicts.go", 'case l.Key <= prev:', 'case l.Key <= prev && false:')],
 "H14-read-accepts-issueless-outcome": [("internal/hl7/hl7.go", '		if len(oo.Issue) == 0 {', '		if len(oo.Issue) == 0 && false {')],
 "H15-read-accepts-issue-without-code": [("internal/hl7/hl7.go", '			if i.Code == "" {', '			if i.Code == "" && false {')],
 "H16-policy-not-compared": [("internal/hl7/stale.go", ' || h.Policy != want.Policy || h.Protocol != want.Protocol {', ' || h.Protocol != want.Protocol {')],
 "H17-batch-env-not-checked": [("internal/hl7/stale.go", '		if got := o.FilePackages[f]; got != summary {', '		if got := o.FilePackages[f]; got != summary && false {')],
 "H18-home-not-rebuilt": [("internal/hl7/env.go", '	if err := os.RemoveAll(filepath.Join(home, ".fhir", "packages")); err != nil {', '	if err := os.RemoveAll(filepath.Join(home, ".fhir", "no-such-dir")); err != nil {')],
 "H19-class-not-checked-against-errors": [("internal/hl7/verdicts.go", '		if err := consistent(l); err != nil {', '		if err := consistent(l); err != nil && false {')],
 "H20-infra-exception-swallowed": [("internal/hl7/hl7.go", '				p.fatal = strings.TrimSpace(m[1])\n\t\t\t}\n\t\t}', '				p.fatal = strings.TrimSpace(m[1])\n\t\t\t\tcontinue\n\t\t\t}\n\t\t}')],
 "H21-header-without-policy-accepted": [("internal/hl7/verdicts.go", '||\n\t\t\t\tw.Header.FHIRVersion == "" || w.Header.Policy == "" || w.Header.Protocol == "" {', ' || w.Header.Protocol == "" {')],
 "Q15-header-without-protocol-accepted": [("internal/hl7/verdicts.go", ' || w.Header.Protocol == "" {', ' {')],
 "H22-cache-replays-entry-without-packages": [("internal/hl7/cache.go", '	if ok && e.Packages == "" {', '	if ok && e.Packages == "" && false {')],
 "H23-policy-hash-ignores-message-id": [("internal/hl7/stale.go", 'fmt.Fprintf(h, "%s\\x00%t\\x00%s\\x00%v\\n", d.MessageID, d.Exception, d.Pattern, d.FHIRVersions)', 'fmt.Fprintf(h, "%t\\x00%s\\x00%v\\n", d.Exception, d.Pattern, d.FHIRVersions)')],
 "H24-stale-accepts-empty-policy": [("internal/hl7/stale.go", ' || h.Policy != want.Policy || ', ' || (h.Policy != "" && h.Policy != want.Policy) || ')],
 "Q1-runs-share-output": [("internal/hl7/hl7.go", 'res := r.one(ctx, f, filepath.Join(work, fmt.Sprintf("run-%06d", i)))', 'res := r.one(ctx, f, filepath.Join(work, fmt.Sprintf("run-%06d", i*0)))')],
 "Q2-pool-without-limit": [("internal/hl7/hl7.go", '	sem := make(chan struct{}, r.workers())', '	sem := make(chan struct{}, len(files)+1)')],
 "Q4-no-output-counted-valid": [("internal/hl7/hl7.go", '	return single{failed: err.Error()}\n}', '	return single{covered: true}\n}')],
 "Q5-cache-records-failed-runs": [("internal/hl7/cache.go", '			case part.Failed[f] != "":', '			case part.Failed[f] != "" && false:')],
 "Q6-cache-without-protocol": [("internal/hl7/cache.go", 'hex.EncodeToString(h[:])[:8], Protocol))', 'hex.EncodeToString(h[:])[:8], ""))')],
 "Q7-operational-failure-ignored": [("internal/hl7/hl7.go", '	if mark := operational(log, file, dir); mark != "" {', '	if mark := operational(log, file, dir); mark != "" && false {')],
 "Q8-cancel-before-recording": [("internal/hl7/cache.go", '		part, runErr := c.Runner.Validate(ctx, chunk, work)\n', '		part, runErr := c.Runner.Validate(ctx, chunk, work)\n\t\tif runErr != nil {\n\t\t\treturn Outcome{}, runErr\n\t\t}\n')],
 "Q9-two-files-per-run": [("internal/hl7/hl7.go", '	errs, log, err := r.run(ctx, []string{file}, dir)', '	errs, log, err := r.run(ctx, []string{file, file}, dir)')],
 "Q10-timeout-blamed-on-file": [("internal/hl7/hl7.go", '	if errors.Is(err, errFileTimeout) {', '	if false {')],
 "Q11-cancel-after-healthy-run-judged": [("internal/hl7/hl7.go", '	if cerr := ctx.Err(); cerr != nil {', '	if cerr := ctx.Err(); cerr != nil && err != nil {')],
 "Q12-file-name-taken-as-operational": [("internal/hl7/hl7.go", '		log = strings.ReplaceAll(log, p, "")', '		_ = p')],
 "Q13-fatal-class-with-output-lost": [("internal/hl7/hl7.go", '\t\t\tcase parsed.fatal != "":', '\t\t\tcase false:')],
 "Q16-announced-exception-without-class-dropped": [("internal/hl7/hl7.go", '\t\t\tcase s.exception == "":', '\t\t\tcase false:')],
 "D1-exclude-ignored": [("internal/gen/valueset.go", '\tfor _, ex := range vs.Compose.Exclude {', '\tfor _, ex := range vs.Compose.Exclude[:0] {')],
 "D2-valuesets-only-union": [("internal/gen/valueset.go", '\t\tif r.System == "" && i == 0 {\n\t\t\tcodes = sub\n', '\t\tif r.System == "" && i >= 0 {\n\t\t\tcodes = append(codes, sub...)\n')],
 "D3-first-package-wins": [("internal/gen/valueset.go", '\treturn all[len(all)-1]\n}\n\n// codeSystemAt', '\treturn all[0]\n}\n\n// codeSystemAt')],
 "D4-version-fallback-unrecorded": [("internal/gen/valueset.go", '\t\treturn all[len(all)-1], true', '\t\treturn all[len(all)-1], false')],
 "D5-system-ignores-its-valuesets": [("internal/gen/valueset.go", '\tfor i, ref := range r.ValueSet {', '\tfor i, ref := range r.ValueSet[:0] {')],
 "D6-filler-display-on-real-code": [("internal/gen/build.go", '\tdisplay, of := b.g.display(c.system, c.version, c.code)\n', '\tdisplay, of := b.g.display(c.system, c.version, c.code)\n\tif display != "" {\n\t\tdisplay = "gen " + c.code + " Ñandú"\n\t}\n')],
 "D7-display-is-the-code": [("internal/gen/valueset.go", '\treturn cs.displays[code], cs.URL + canonicalSep + cs.Version', '\treturn code, cs.URL + canonicalSep + cs.Version')],
 "D8-no-display-written": [("internal/gen/build.go", '\tdisplay, of := b.g.display(c.system, c.version, c.code)\n\tif display == "" {', '\tdisplay, of := b.g.display(c.system, c.version, c.code)\n\tif display == "" || true {')],
 "D9-display-of-first-package": [("internal/gen/valueset.go", '\tcs, _ := g.codeSystemAt(system, version)\n\tif cs == nil || cs.displays[code] == "" {', '\tcs, _ := g.codeSystemAt(system, version)\n\tif all := g.codeSystems[system]; len(all) > 0 {\n\t\tcs = all[0]\n\t}\n\tif cs == nil || cs.displays[code] == "" {')],
 "D10-oracle-ignores-value-type": [("generated_test.go", '\t\tif n.Type == kindOf(v.Type()) {', '\t\tif n.Type == kindOf(v.Type()) && false {')],
 "D11-oracle-picks-first-candidate": [("generated_test.go", '!sameExpectation(x, y) {', '!sameExpectation(x, y) && false {')],
 "D12-c6-accepts-valueset-include": [("internal/gen/valueset.go", '\treturn r.System != "" && len(r.Concept) == 0 && len(r.Filter) == 0 && len(r.ValueSet) == 0 && r.Version == ""', '\treturn r.System != "" && len(r.Concept) == 0 && len(r.Filter) == 0 && r.Version == ""')],
 "D13-c6-takes-versioned-enumerations": [("internal/gen/valueset.go", '\t\t\tif inc.System == "" || inc.Version != "" {\n\t\t\t\tcontinue\n\t\t\t}\n\t\t\tfor _, c := range inc.Concept {', '\t\t\tif inc.System == "" {\n\t\t\t\tcontinue\n\t\t\t}\n\t\t\tfor _, c := range inc.Concept {')],
 "D14-c6-disabled": [("internal/gen/valueset.go", '\t\t\tif cs == nil && wholeSystem(r) {', '\t\t\tif cs == nil && wholeSystem(r) && false {')],
 "D15-c6-codes-unsorted": [("internal/gen/valueset.go", '\t\t\tsort.Strings(codes)\n', '')],
 "D16-c9-writes-the-filler": [("internal/gen/build.go", '\t\tif !b.v.unsourced && b.g.unsourced(e, t) {', '\t\tif !b.v.unsourced && b.g.unsourced(e, t) && false {')],
 "D17-c9-no-unsourced-variant": [("internal/gen/build.go", '\t\tif !added {', '\t\tif !added || true {')],
 "D18-c9-ignores-strength": [("internal/gen/build.go", '\tif e.Min > 0 || e.Binding == nil || e.Binding.Strength != bindingRequired || e.Binding.ValueSet == "" {', '\tif e.Min > 0 || e.Binding == nil || e.Binding.ValueSet == "" {')],
 "D19-c9-skips-mandatory": [("internal/gen/build.go", '\tif e.Min > 0 || e.Binding == nil || e.Binding.Strength != bindingRequired || e.Binding.ValueSet == "" {', '\tif e.Binding == nil || e.Binding.Strength != bindingRequired || e.Binding.ValueSet == "" {')],
 "D20-c1-text-resource-id": [("internal/gen/build.go", '\t\t\tgrammar = typeID\n', '\t\t\tgrammar = code\n')],
 "D21-c2-canonical-on-example-org": [("internal/gen/catalog.go", '\treturn placeholderURL + "/" + target + "/gen-" + pathHash(loc) + "|1.0"', '\treturn "http://example.org/fhir/" + target + "/gen-" + pathHash(loc) + "|1.0"')],
 "D22-c3-version-on-real-code": [("internal/gen/build.go", '\tcoding := map[string]any{keySystem: system, keyCode: code}\n\tif bound {\n', '\tcoding := map[string]any{keySystem: system, keyCode: code}\n\tif bound {\n\t\tcoding[keyVersion] = "gen-" + h + versionSuffix\n\t\tb.leaf(codingLoc+"."+keyVersion, typeString, "gen-"+h+versionSuffix, false)\n')],
 "D23-c7-filler-use": [("internal/gen/build.go", '\t\t\tif codes := b.g.expand(ce); len(codes) > 0 {\n\t\t\t\tu := codes[i%len(codes)].code', '\t\t\tif codes := b.g.expand(ce); len(codes) < 0 {\n\t\t\t\tu := codes[i%len(codes)].code')],
 "D24-c10-object-only-with-id": [("internal/gen/build.go", '\treturn len(obj) == 0 || (len(obj) == 1 && hasID)', '\treturn len(obj) == 0 || (len(obj) == 1 && hasID && false)')],
 "D25-c10-narrative-without-div": [("internal/gen/catalog.go", 'var skippedTypes = map[string]bool{typeResource: true}', 'var skippedTypes = map[string]bool{"xhtml": true, typeResource: true}')],
 "D26-c11-list-repeats-codes": [("internal/gen/build.go", '\tif len(codes) > 0 && len(codes) < n {\n\t\tn = len(codes)\n\t}', '')],
 "D27-c11-second-coding-repeats": [("internal/gen/build.go", '\tif codes := b.g.expand(e); len(codes) > 1 {\n\t\tc := codes[(i+1)%len(codes)]', '\tif codes := b.g.expand(e); len(codes) > 0 {\n\t\tc := codes[(i+1)%len(codes)]')],
 "D28-c12-empty-contained": [("internal/gen/build.go", '\tif sd, ok := b.g.sds[target]; ok {\n\t\tloc := b.root', '\tif sd, ok := b.g.sds[target]; ok && false {\n\t\tloc := b.root')],
 "D29-c12-optional-root": [("internal/gen/build.go", 'root: b.root, mandatoryRoot: true}', 'root: b.root}')],
 "D30-c10-mandatory-not-refilled": [("internal/gen/build.go", '\tif (!complete || onlyID(obj)) && mandatory && b.unbounded == 0 {', '\tif (!complete || onlyID(obj)) && mandatory && b.unbounded < 0 {')],
 "D31-c10-incomplete-optional-written": [("internal/gen/build.go", '\tif onlyID(obj) || (!complete && !mandatory) {', '\tif onlyID(obj) {')],
 "D32-forbidden-system-as-code": [("hl7_causes_test.go", '\t\tif n.FromBinding && n.Binding != "" && n.Type == "code" {', '\t\tif n.FromBinding && n.Binding != "" {')],
 "D36-forbidden-edges-exempt": [("hl7_causes_test.go", '\t\tif n.FromBinding && n.Binding != "" && n.Type == "code" {', '\t\tif n.FromBinding && n.Binding != "" && n.Edge == "" && n.Type == "code" {')],
 "D35-forbidden-c7-anywhere": [("hl7_causes_test.go", '\treturn ok && n.Edge == gen.EdgeContactPointNoValue && strings.HasSuffix(loc, ".use")', '\treturn ok && n.Type != "" && strings.HasSuffix(loc, ".use")')],
 "D37-c5-repeated-code-display": [("internal/gen/gen.go", '\t\tif n > 1 {\n\t\t\tdelete(out, code)', '\t\tif n > 99 {\n\t\t\tdelete(out, code)')],
 "D38-exception-never-explained": [("internal/hl7/judge.go", '\treturn d.Exception && d.re.MatchString(exception)', '\treturn false && d.re.MatchString(exception)')],
 "D39-exception-divergence-explains-issue": [("internal/hl7/judge.go", '\treturn !d.Exception && d.MessageID == i.MessageID && d.re.MatchString(i.Text)', '\treturn d.MessageID == i.MessageID && d.re.MatchString(i.Text)')],
 "D40-issue-divergence-explains-exception": [("internal/hl7/judge.go", '\treturn d.Exception && d.re.MatchString(exception)', '\treturn d.re.MatchString(exception)')],
 "D41-no-verdict-with-errors-read": [("internal/hl7/verdicts.go", '\tcase l.Class == ClassNoVerdict && len(l.Errors) > 0:', '\tcase l.Class == ClassNoVerdict && len(l.Errors) > 99:')],
 "D42-exception-with-message-id-loaded": [("internal/hl7/judge.go", '\t\tcase d.Exception && d.MessageID != "":', '\t\tcase d.Exception && d.MessageID == "-":')],
 "D43-policy-ignores-exception-flag": [("internal/hl7/stale.go", 'd.MessageID, d.Exception, d.Pattern, d.FHIRVersions)', 'd.MessageID, false, d.Pattern, d.FHIRVersions)')],
 "D45-exclude-of-partial-keeps-codes": [("internal/gen/valueset.go", '\t\t\tif drop[c.key()] || p.covers(c.system) {', '\t\t\tif drop[c.key()] {')],
 "D46-code-in-empty-official-expansion": [("internal/gen/valueset.go", '\tvisiting[id] = true\n', '\tif strings.HasSuffix(url, "/message-events") {\n\t\treturn []coded{{system: "http://mutation.test/cs", code: "outside"}}, nil\n\t}\n\tvisiting[id] = true\n')],
 "D47-binding-fallback-unrecorded": [("internal/gen/valueset.go", '\t\t\tif vs := g.valueSetAt(u, v); vs != nil && vs.Version != v {', '\t\t\tif vs := g.valueSetAt(u, v); vs != nil && vs.Version != v && false {')],
 "D48-unsourced-only-for-base": [("internal/gen/build.go", '\tfor k, locs := range skipped {', '\tfor k, locs := range skipped[:1] {')],
 "D49-c7-rule-needs-bound-use": [("hl7_causes_test.go", '\treturn ok && n.Edge == gen.EdgeContactPointNoValue', '\treturn ok && n.FromBinding && n.Edge == gen.EdgeContactPointNoValue')],
 "D50-c5-rule-by-display-mark": [("hl7_causes_test.go", 'NO_VALID_DISPLAY_FOUND_NONE_FOR_LANG_ERR)$`), boundCoding, true},', 'NO_VALID_DISPLAY_FOUND_NONE_FOR_LANG_ERR)$`), func(ix nodeIndex, loc string) bool {\n\t\tnodes, _ := ix.codesAt(loc)\n\t\tfor _, n := range nodes {\n\t\t\tif n.DisplayOf != "" {\n\t\t\t\treturn true\n\t\t\t}\n\t\t}\n\t\treturn false\n\t}, true},')],
 "D51-cache-path-absolute-home": [("internal/hl7/cache.go", '\t\thome = rel\n', '\t\t_ = rel\n')],
 "D52-direct-filtered-exclude-kept": [("internal/gen/valueset.go", '\t\t\treturn nil, partial{r.System: true}\n\t\tcase len(r.Concept) > 0:', '\t\t\treturn nil, nil\n\t\tcase len(r.Concept) > 0:')],
 "D53-cycle-by-url-only": [("internal/gen/valueset.go", '\tid := vs.URL + canonicalSep + vs.Version\n', '\tid := vs.URL\n')],
 "D54-unsourced-skip-by-element-name": [("internal/gen/build.go", '\t\t\tb.skipped[loc+"."+key] = true', '\t\t\tb.skipped[loc+"."+name] = true')],
 "D55-unprovenanced-code-with-terminology": [("internal/gen/valueset.go", '\tvisiting[id] = true\n', '\tif len(g.overrides) > 0 && strings.HasSuffix(url, "/message-events") {\n\t\treturn []coded{{system: "http://mutation.test/cs", code: "outside"}}, nil\n\t}\n\tvisiting[id] = true\n')],
 "D56-fallbacks-of-winner-only": [("internal/gen/valueset.go", '\t\tfor _, vs := range all {\n', '\t\tfor _, vs := range all[len(all)-1:] {\n')],
 "D57-coding-of-any-code-suffix": [("hl7_causes_test.go", '\tif i := strings.LastIndexByte(loc, \'.\'); i > 0 && ix.typeOf(loc[:i]) == codingType {', '\tif i := strings.LastIndexByte(loc, \'.\'); i > 0 {')],
 "D59-leaf-judged-by-its-parent": [("hl7_causes_test.go", '\tif i := strings.LastIndexByte(loc, \'.\'); i > 0 && ix.typeOf(loc[:i]) == codingType {', '\tif i := strings.LastIndexByte(loc, \'.\'); i > 0 && ix.typeOf(loc[:i]) == codingType && false {')],
 "D58-own-exclude-not-partial": [("internal/gen/valueset.go", '\t\t// Quitar de más deja fuera miembros: la expansión queda parcial ahí.\n\t\tpart = part.add(p)\n', '')],
 "D60-typeof-ignores-content-reference": [("internal/gen/typeof.go", '\t\tcase e.ContentReference != "":', '\t\tcase false:')],
 "D61-typeof-ignores-contained-type": [("internal/gen/typeof.go", '\t\t\tsd, path, typ = g.sds[ct], ct, ct\n', '\t\t\t_ = ct\n')],
 "D62-fallback-from-without-version": [("internal/gen/valueset.go", 'add(VersionFallback{From: url + canonicalSep + vs.Version, System: r.System,', 'add(VersionFallback{From: url, System: r.System,')],
 "D63-typeof-contained-collection": [("internal/gen/typeof.go", '\t\tif name == keyContained && index >= 0 {', '\t\tif name == keyContained {')],
 "D64-codeless-coding-judged": [("hl7_causes_test.go", '\t\t// por su código: sale como sin juzgar, no en silencio (Fable, ronda 4).\n\t\treturn nil, false', '\t\t// por su código: sale como sin juzgar, no en silencio (Fable, ronda 4).\n\t\treturn nil, true')],
 "D65-type-profile-ignored": [("internal/gen/build.go", "\tfor _, p := range t.Profile {\n\t\t// Un canonical", "\tfor _, p := range t.Profile[:0] {\n\t\t// Un canonical")],
 "D73-profile-ignored-when-nested": [("internal/gen/build.go", "\ttsd := b.g.typeSD(t)\n\tstart := len(b.nodes)", "\ttsd := b.g.typeSD(t)\n\tif depth > 1 {\n\t\ttsd = b.g.sds[t.Code]\n\t}\n\tstart := len(b.nodes)")],
 "D70-profile-version-ignored": [("internal/gen/build.go", "(version == \"\" || psd.Version == version)", "(version == \"\" || true)")],
 "D71-versioned-profile-not-found": [("internal/gen/build.go", "psd, ok := g.sds[url]", "psd, ok := g.sds[url+p[len(url):]]")],
 "D72-attachment-without-data-digested": [("internal/gen/catalog.go", "\tif hasData {\n\t\tsize, hash, ok = attachmentDigest(data)\n\t}", "\tsize, hash, ok = attachmentDigest(data)\n\t_ = hasData")],
 "D66-hash-of-the-base64-text": [("internal/gen/catalog.go", "sum := sha1.Sum(raw)", "sum := sha1.Sum([]byte(data))")],
 "D67-size-of-the-base64-text": [("internal/gen/catalog.go", "return len(raw), base64.StdEncoding.EncodeToString(sum[:]), true", "return len(data), base64.StdEncoding.EncodeToString(sum[:]), true")],
 "D68-size-kept-without-data": [("internal/gen/catalog.go", "\t\tdelete(obj, keySize)\n\t\tdelete(obj, keyHash)\n", "")],
 "D69-attachment-not-derived": [("internal/gen/build.go", "ok && isObj && t.Code == typeAttachment {", "ok && isObj && t.Code == typeAttachment+\"-\" {")],
 "D44-c12-contained-anywhere": [("internal/gen/build.go", '\t\t\tif !b.g.definesContained(b.root) {', '\t\t\tif false && !b.g.definesContained(b.root) {')],
 "D33-forbidden-leaf-not-stripped": [("hl7_causes_test.go", '\t\tif c, ok := ix.nodes[loc[:i]+".code"]; ok {', '\t\tif c, ok := ix.nodes[loc[:i]+".code"]; ok && false {')],
 "D34-forbidden-unjudged-ignored": [("hl7_causes_test.go", '\t\t\t\t\t\tunjudged = append(unjudged, fmt.Sprintf("%s %s at %s", key, e.ID, loc))', '\t\t\t\t\t\t_ = fmt.Sprintf("%s %s at %s", key, e.ID, loc)')],
 "Q14-stale-ignores-protocol": [("internal/hl7/stale.go", ' || h.Protocol != want.Protocol {', ' {')],
 "W1-urn-type-not-resource-plus-X8": [("internal/gen/build.go", '		r[keyType] = target\n\t\tb.leaf(loc+"."+keyType, typeURI, target, true)\n\t\tb.leaf(loc+"."+keyReference, typeString, ref, false)', '		if b.edge == EdgeReferenceURNType {\n\t\t\ttarget = "http://example.org/gen/" + pathHash(loc)\n\t\t}\n\t\tr[keyType] = target\n\t\tb.leaf(loc+"."+keyType, typeURI, target, b.edge != EdgeReferenceURNType)\n\t\tb.leaf(loc+"."+keyReference, typeString, ref, false)'), ("adr001.go", 'r.Kind != KindContained && r.Kind != KindUnknown {', 'r.Kind != KindContained && r.Kind != KindUnknown && r.Kind != KindURN {')],
 "W2-urn-type-not-resource": [("internal/gen/build.go", '		r[keyType] = target\n\t\tb.leaf(loc+"."+keyType, typeURI, target, true)\n\t\tb.leaf(loc+"."+keyReference, typeString, ref, false)', '		if b.edge == EdgeReferenceURNType {\n\t\t\ttarget = "http://example.org/gen/" + pathHash(loc)\n\t\t}\n\t\tr[keyType] = target\n\t\tb.leaf(loc+"."+keyType, typeURI, target, b.edge != EdgeReferenceURNType)\n\t\tb.leaf(loc+"."+keyReference, typeString, ref, false)')],
 "W3-singleton-path-adds-entry": [("extractor.go", '		res.warn(sp, "evaluation error: "+err.Error())\n\t\treturn', '		res.warn(sp, "evaluation error: "+err.Error())\n\t\tres.Index.addToken(sp.Code, Token{Code: "x"})\n\t\treturn')],
 "W4-edgeat-parent": [("internal/gen/build.go", '		defer func() { b.edge, b.edgeAt = "", "" }()\n\t\tb.edgeAt = loc\n\t\tb.edgeIndex++', '		defer func() { b.edge, b.edgeAt = "", "" }()\n\t\tb.edgeAt = loc[:strings.LastIndex(loc, ".")]\n\t\tb.edgeIndex++')],
 'F7-identifier-type-text-reverted': [('adr001.go', 'if !hasSystem && !hasValue && tok.Text == "" {', 'if !hasSystem && !hasValue {')],
 'F9-urn-type-not-from-reference-type': [('source_rules_test.go', '\t\tif cand == r {', '\t\tif cand.URL == r.URL && cand.Kind == r.Kind && cand.ID == r.ID && cand.Version == r.Version && cand.IdentifierSystem == r.IdentifierSystem && cand.IdentifierValue == r.IdentifierValue {')],
 'F14-token-text-not-associated': [('source_rules_test.go', '\tif t.Display != str(o.obj, "display") || t.Text != tokenText(o) {', '\tif t.Display != str(o.obj, "display") {')],
 'F16-reference-id-not-exact': [('source_rules_test.go', '\t\tif cand == r {', '\t\tif cand.URL == r.URL && cand.Kind == r.Kind && cand.Type == r.Type && strings.HasPrefix(cand.ID, r.ID) && cand.Version == r.Version && cand.IdentifierSystem == r.IdentifierSystem && cand.IdentifierValue == r.IdentifierValue {')],
 'F17-reference-kind-ignored': [('source_rules_test.go', '\t\tif cand == r {', '\t\tif cand.URL == r.URL && cand.Type == r.Type && cand.ID == r.ID && cand.Version == r.Version && cand.IdentifierSystem == r.IdentifierSystem && cand.IdentifierValue == r.IdentifierValue {')],
 'F18-keyless-token-any-object': [('source_rules_test.go', '\t\treturn (t.Display != "" || t.Text != "") && !hasIndexableCoding(o.obj)', '\t\treturn true')],
 'F19-reference-version-ignored': [('source_rules_test.go', '\t\tif cand == r {', '\t\tif cand.URL == r.URL && cand.Kind == r.Kind && cand.Type == r.Type && cand.ID == r.ID && cand.IdentifierSystem == r.IdentifierSystem && cand.IdentifierValue == r.IdentifierValue {')],
 'F20-logical-type-not-a-resource': [('source_rules_test.go', '\t\tif t := str(o.obj, "type"); isResource(t) {', '\t\tif t := str(o.obj, "type"); true {')],
 'F21-identifier-types-not-from-raw': [('source_rules_test.go', '\tif !sameTypes(o.obj, t.Types) {', '\tif false {')],
 'F22-primitive-any-code': [('source_rules_test.go', 'len(t.Types) == 0 && t.Code == *o.prim', 'len(t.Types) == 0')],
 'F23-text-only-beside-coded': [('source_rules_test.go', '\t\treturn (t.Display != "" || t.Text != "") && !hasIndexableCoding(o.obj)', '\t\treturn (t.Display != "" || t.Text != "")')],
 'F27-any-capitalized-type': [('source_rules_test.go', '\tliteral := m != nil && isResource(m[2])', '\tliteral := m != nil')],
 'F31-unknown-takes-reference-type': [('source_rules_test.go', '\tif r.Kind != searchindex.KindUnknown && r.Type == "" && rtype != "" && isResource(rtype) {', '\tif r.Type == "" && rtype != "" && isResource(rtype) {')],
 'F32-sources-at-any-depth': [('source_rules_test.go', 'func isSource(o rawNode) bool {\n', 'func isSource(o rawNode) bool {\n\tif true {\n\t\treturn true\n\t}\n')],
 'F33-canonical-version-dropped': [('source_rules_test.go', '{{Kind: searchindex.KindCanonical, URL: url, Version: version}}', '{{Kind: searchindex.KindCanonical, URL: url, Version: version}, {Kind: searchindex.KindCanonical, URL: url}}')],
 'F34-contactpoint-any-value': [('source_rules_test.go', 't.Code != "" && t.Code == str(o.obj, "value")', 't.Code != ""')],
 'F36-token-kind-not-checked': [('source_rules_test.go', 'func kindFits(o rawNode, kind string) bool {\n', 'func kindFits(o rawNode, kind string) bool {\n\tif true {\n\t\treturn true\n\t}\n')],
 'F42-any-urn': [('source_rules_test.go', 'case strings.HasPrefix(text, "urn:uuid:"), strings.HasPrefix(text, "urn:oid:"):', 'case strings.HasPrefix(text, "urn:"):')],
 'F43-contained-any-id': [('source_rules_test.go', 'if id := text[1:]; id == "" || idGrammar.MatchString(id) {', 'if id := text[1:]; true {')],
 'F44-conditional-is-literal': [('source_rules_test.go', '\tcase strings.ContainsAny(text, "?#"):\n\t\t// ADR-002', '\tcase false:\n\t\t// ADR-002')],
 'F46-string-from-any-field': [('source_rules_test.go', '\t\tfor _, f := range stringFields {\n\t\t\tswitch x := obj[f].(type) {', '\t\tfor f := range obj {\n\t\t\tswitch x := obj[f].(type) {')],
 'F57-text-fallback-beside-display': [('source_rules_test.go', 'str(cm, "code") != "" || str(cm, "display") != "")', 'str(cm, "code") != "")')],
 'T1-fraction-width-second': [('date.go', '\treturn time.Millisecond\n}', '\treturn time.Second\n}')],
 'T2-everything-warns': [('adr001.go', '\tm, ok := momentOf(v)\n\tif !ok {', '\tm, ok := momentOf(v)\n\tif !ok || true {')],
 'T3-period-unsupported': [('adr001.go', '\tcase t == typePeriod:', '\tcase t == typePeriod && false:')],
 'T4-day-twice-as-long': [('datebounds/datebounds.go', '\tnext := time.Date(ny, nm, nd, 0, 0, 0, 0, time.UTC)', '\tnext := time.Date(ny, nm, nd+1, 0, 0, 0, 0, time.UTC)')],
 'T5-mixed-zone-in-loc': [('adr001.go', 'if okS && okE && ms.hasZone != me.hasZone {', 'if okS && okE && ms.hasZone != me.hasZone && false {')],
 'T6-no-zone-not-warned': [('adr001.go', '\tif m.hasTime() && !m.hasZone {\n\t\twarn(reasonNoZone)', '\tif false {\n\t\twarn(reasonNoZone)')],
 'T7-zero-width': [('date.go', '\t\tend = end.Add(m.width())\n', '')],
 'T8-period-end-never-open': [('adr001.go', 'out := DateRange{OpenStart: !hasStart, OpenEnd: !hasEnd}', 'out := DateRange{OpenStart: !hasStart}')],
 'T9-timing-ignores-boundsperiod': [('adr001.go', 'if bp, ok := object(repeat, "boundsPeriod"); ok {', 'if bp, ok := object(repeat, "boundsPeriod"); ok && false {')],
 'T10-hull-closes-open-bound': [('date.go', '\t\tif r.OpenEnd || (!out.OpenEnd && r.End.After(out.End)) {', '\t\tif !out.OpenEnd && !r.OpenEnd && r.End.After(out.End) {')],
 'T11-inverted-accepted': [('adr001.go', '\tif hasStart && hasEnd && !out.Start.Before(out.End) {', '\tif false {')],
 'T12-repeated-time-first-reading': [('date.go', '\t\t\tstart, end = earliest(start, r), latest(end, r)', '\t\t\t_ = r')],
 'T13-missing-day-indexed': [('adr001.go', '\tcase s.noDay && !bound:', '\tcase false:')],
 'T14-string-read-as-date': [('adr001.go', '\tcase x.isDateType(t):', '\tcase x.isDateType(t) || t == typeString:')],
 'T15-leap-second-clamped': [('date.go', 'm.hour, m.minute, m.second, m.ms*int(time.Millisecond)', 'm.hour, m.minute, min(m.second, 59), m.ms*int(time.Millisecond)')],
 'T16-missing-time-indexed': [('adr001.go', '\tcase s.noTime:\n\t\twarn(reasonNoLocalTime)\n\t\treturn DateRange{}, false', '\tcase s.noTime:\n\t\twarn(reasonNoLocalTime)')],
 'T17-second-as-millisecond': [('date.go', '\t\tcase types.DTSecondPrecision:\n\t\t\tm.precision = PrecisionSecond', '\t\tcase types.DTSecondPrecision:\n\t\t\tm.precision = PrecisionMillisecond')],
 'T18-month-two-months-long': [('date.go', 'last := time.Date(m.year, time.Month(month)+1, 0, 0, 0, 0, 0, time.UTC).Day()', 'last := time.Date(m.year, time.Month(month)+2, 0, 0, 0, 0, 0, time.UTC).Day()')],
 'T19-loc-ignored': [('extractor.go', 'return x.date(v, dateSink{loc: loc, add: sink.date,', 'return x.date(v, dateSink{loc: nil, add: sink.date,')],
 'T20-period-silently-dropped': [('adr001.go', '\t\tr, ok := x.periodRange(o, sink.loc, sink.warn)\n\t\tif !ok {\n\t\t\treturn reported\n\t\t}\n\t\tsink.add(r)', '\t\tr, ok := x.periodRange(o, sink.loc, sink.warn)\n\t\tif !ok {\n\t\t\treturn reported\n\t\t}\n\t\t_ = r')],
 'T21-date-with-time-valid': [('adr001.go', '\tcase x.isA(t, typeDate):\n\t\treturn !m.hasTime()', '\tcase x.isA(t, typeDate):\n\t\treturn true')],
 'T22-minute-valid': [('adr001.go', '\treturn !m.hasTime() || m.precision >= PrecisionSecond\n}', '\treturn true\n}')],
 'T23-server-start-of-day': [('datebounds/datebounds.go', '\tstart, end, ok, err := dayHull(y, m, d, loc)\n', '\tif true {\n\t\tsod := func(y int, m time.Month, d int) time.Time {\n\t\t\tif loc == nil {\n\t\t\t\tloc = time.UTC\n\t\t\t}\n\t\t\tt := time.Date(y, m, d, 0, 0, 0, 0, loc)\n\t\t\tif t.Year() == y && t.Month() == m && t.Day() == d {\n\t\t\t\treturn t\n\t\t\t}\n\t\t\tfor h := 1; h <= 6; h++ {\n\t\t\t\tif c := time.Date(y, m, d, h, 0, 0, 0, loc); c.Year() == y && c.Month() == m && c.Day() == d {\n\t\t\t\t\treturn c\n\t\t\t\t}\n\t\t\t}\n\t\t\treturn t\n\t\t}\n\t\tny, nm, nd := NextCalendarDay(y, m, d)\n\t\treturn sod(y, m, d), sod(ny, nm, nd), nil\n\t}\n\tstart, end, ok, err := dayHull(y, m, d, loc)\n')],
 'T24-timing-bad-event-drops-all': [('adr001.go', '\t\tif r, ok := x.primitiveRange(e, sink.loc, sink.warn, false); ok {\n\t\t\tranges = append(ranges, r)\n\t\t}', '\t\tr, ok := x.primitiveRange(e, sink.loc, sink.warn, false)\n\t\tif !ok {\n\t\t\treturn reported\n\t\t}\n\t\tranges = append(ranges, r)')],
 'T25-oracle-fraction-second': [('generated_test.go', '\t\tend, p = start.Add(time.Millisecond), searchindex.PrecisionMillisecond', '\t\tend, p = start.Add(time.Second), searchindex.PrecisionMillisecond')],
 'T26-oracle-period-open-closed': [('generated_test.go', '\t\tout := searchindex.DateRange{OpenStart: start == "", OpenEnd: end == ""}', '\t\tout := searchindex.DateRange{}')],
 'T27-day-value-silently-dropped': [('adr001.go', '\t\tsink.add(r)\n\t\treturn produced\n\tcase t == typePeriod:', '\t\tif m, _ := momentOf(v); m.precision == PrecisionDay {\n\t\t\treturn produced\n\t\t}\n\t\tsink.add(r)\n\t\treturn produced\n\tcase t == typePeriod:')],
 # Plan 002a, ronda 1 del review: una mutación por corrección.
 'R1-first-instant-bisection': [('datebounds/datebounds.go', '\tstart, end, ok, err := dayHull(y, m, d, loc)\n', '\tif true {\n\t\tfirst := func(y int, m time.Month, d int) time.Time {\n\t\t\tif loc == nil {\n\t\t\t\tloc = time.UTC\n\t\t\t}\n\t\t\tnominal := time.Date(y, m, d, 0, 0, 0, 0, loc)\n\t\t\ttarget := time.Date(y, m, d, 0, 0, 0, 0, time.UTC)\n\t\t\tlo, hi := nominal.Add(-48*time.Hour).Unix(), nominal.Add(48*time.Hour).Unix()\n\t\t\tfor lo < hi {\n\t\t\t\tmid := lo + (hi-lo)/2\n\t\t\t\tly, lm, ld := time.Unix(mid, 0).In(loc).Date()\n\t\t\t\tif time.Date(ly, lm, ld, 0, 0, 0, 0, time.UTC).Before(target) {\n\t\t\t\t\tlo = mid + 1\n\t\t\t\t} else {\n\t\t\t\t\thi = mid\n\t\t\t\t}\n\t\t\t}\n\t\t\treturn time.Unix(lo, 0).In(loc)\n\t\t}\n\t\tny, nm, nd := NextCalendarDay(y, m, d)\n\t\treturn first(y, m, d), first(ny, nm, nd), nil\n\t}\n\tstart, end, ok, err := dayHull(y, m, d, loc)\n')],
 'R2-zone-bounds-guessed': [('datebounds/datebounds.go', '\t\tcase !segEnd.After(t):\n\t\t\treturn time.Time{}, time.Time{}, false, ErrZoneBounds', '\t\tcase !segEnd.After(t):\n\t\t\tsegEnd = to')],
 'R3-zone-error-not-warned': [('adr001.go', '\tcase s.zoneErr:\n\t\twarn(reasonZoneData)\n', '\tcase s.zoneErr:\n')],
 'R4-drops-any-count-between': [('date_coverage_test.go', '\t\t\t\t\tnext[k+c] = true\n', '\t\t\t\t\tfor j := 0; j <= c; j++ {\n\t\t\t\t\t\tnext[k+j] = next[k+j] || j == c || w > 0\n\t\t\t\t\t}\n')],
 'R5-no-probe-a-day-before': [('date.go', '[]time.Time{wall.Add(-24 * time.Hour), wall, wall.Add(24 * time.Hour)}', '[]time.Time{wall, wall.Add(24 * time.Hour)}')],
 'R6-period-ends-where-next-starts': [('datebounds/datebounds.go', '\tif _, end, err = LocalDayBounds(y2, m2, d2, loc); err != nil {', '\tny, nm, nd := NextCalendarDay(y2, m2, d2)\n\tif end, _, err = LocalDayBounds(ny, nm, nd, loc); err != nil {')],
 'R7-hull-closes-open-start': [('date.go', '\t\tif r.OpenStart || (!out.OpenStart && r.Start.Before(out.Start)) {', '\t\tif !out.OpenStart && !r.OpenStart && r.Start.Before(out.Start) {')],
 'R8-period-bound-on-missing-day-rejected': [('adr001.go', '\tcase s.noDay && !bound:', '\tcase s.noDay:')],
 'R9-instant-without-zone-valid': [('adr001.go', '\t\treturn m.precision >= PrecisionSecond && m.hasZone', '\t\treturn m.precision >= PrecisionSecond')],
 'R10-gen-skips-age': [('internal/gen/build.go', '\t\t\tif b.v.choice < len(types) {', '\t\t\tif b.v.choice < len(types) && types[b.v.choice].Code != "Age" {')],
 'R11-bad-event-cuts-the-rest': [('adr001.go', '\t\tif r, ok := x.primitiveRange(e, sink.loc, sink.warn, false); ok {\n\t\t\tranges = append(ranges, r)\n\t\t}', '\t\tr, ok := x.primitiveRange(e, sink.loc, sink.warn, false)\n\t\tif !ok {\n\t\t\tbreak\n\t\t}\n\t\tranges = append(ranges, r)')],
 'R12-loss-spreads-to-the-day-before': [('datebounds/datebounds.go', '\tstart, end, ok, err := dayHull(y, m, d, loc)\n', '\tstart, end, ok, err := dayHull(y, m, d, loc)\n\tif ny, nm, nd := NextCalendarDay(y, m, d); err == nil {\n\t\t_, _, _, err = dayHull(ny, nm, nd, loc)\n\t}\n')],
# Plan 002b: compareDates, su emparejamiento, el oráculo ampliado, la
 # sustitución y los veredictos esperados de HL7 (§11.5).
 'B18-oracle-mixed-zone-in-utc': [('generated_test.go', 'if errS == nil && errE == nil && zs != ze {', 'if errS == nil && errE == nil && zs != ze && false {')],
 'B19-oracle-no-zone-not-warned': [('generated_test.go', '\t\tout = append(out, wantNoZone)\n', '')],
 'B20-oracle-bad-event-stops': [('generated_test.go', '\t\t\t\te.reasons = append(e.reasons, wantUnparseable)\n\t\t\t\tcontinue', '\t\t\t\te.reasons = append(e.reasons, wantUnparseable)\n\t\t\t\treturn')],
 'B21-hl7-expected-verdict-flipped': [('hl7_dateforms_test.go', '{"2020", "2020-01"}: {"R4": false,', '{"2020", "2020-01"}: {"R4": true,')],
 # Ronda 1 del review del 002b: cada corrección tiene su mutación.
 'K1-comparator-lost': [('adr001.go', 'q.Comparator, _ = o.ReadString("comparator")', '_, _ = o.ReadString("comparator")')],
 'K2-scale-lost': [('adr001.go', '\tcase types.Decimal:\n\t\treturn n.Value(), true', '\tcase types.Decimal:\n\t\treturn decimal.RequireFromString(n.Value().String()), true')],
 'K3-zero-for-missing-value': [('adr001.go', '\traw, ok := o.Get("value")\n\tif !ok {\n\t\treturn Quantity{}, reasonQuantityNoValue\n\t}', '\traw, ok := o.Get("value")\n\tif !ok {\n\t\treturn Quantity{Value: decimal.Zero}, ""\n\t}')],
 'K4-range-as-two-points': [('adr001.go', '\tsink.add(r)\n\treturn produced\n}\n\nfunc sameUnit', '\tfor _, b := range bounds {\n\t\tif b != nil {\n\t\t\tsink.add(*b)\n\t\t}\n\t}\n\treturn produced\n}\n\nfunc sameUnit')],
 'K5-integer-derivative-rejected': [('adr001.go', 'integer := t == types.TypeNameInteger || x.isA(t, typeInteger)', 'integer := t == types.TypeNameInteger || t == typeInteger')],
 'K6-money-without-system': [('adr001.go', 'q.System, _ = x.defs.BindingSystem(typeMoney + ".currency")', '_, _ = x.defs.BindingSystem(typeMoney + ".currency")')],
 'K7-canonical-through-float': [('ucum/ucum.go', '\tv, exact := round(p.Value, halfEven)', '\tf, _ := p.Value.Float64()\n\tv, exact := decimal.NewFromFloat(f), true')],
 'K8-non-rational-canonicalized': [('ucum/ucum.go', '"math/big"', '"errors"\n\t"math/big"'),
   ('ucum/ucum.go', '\tp, err := c.svc.CanonicalRat(value.Rat(), code)\n', '\tp, err := c.svc.CanonicalRat(value.Rat(), code)\n\tif errors.Is(err, ucum.ErrNotRational) {\n\t\treturn ucum.RatPair{Value: value.Rat(), Code: code}, true\n\t}\n')],
 'K9-range-units-from-low': [('adr001.go', '\t\tsink.warn(reasonRangeUnits)\n', '\t\tsink.warn(reasonRangeUnits)\n\t\tr.System, r.Code, r.Unit = r.Low.System, r.Low.Code, r.Low.Unit\n')],
 'K10-sampled-ignores-factor': [('adr001.go', 'd = d.Mul(factor).Add(base.Value)', '_ = factor\n\t\td = d.Add(base.Value)')],
 'K11-sampled-reads-codes-as-zero': [('adr001.go', '\t\tif sampledNonValues[field] {\n\t\t\tcontinue\n\t\t}', '\t\tif sampledNonValues[field] {\n\t\t\tfield = "0"\n\t\t}')],
 'K12-count-accepted': [('adr001.go', 'if x.isA(t, typeCount) || x.isA(t, typeDistance) || !isObject {', 'if x.isA(t, typeDistance) || !isObject {')],
 'K13-canonical-outside-ucum': [('adr001.go', 'if x.canon == nil || q.System != types.UCUMSystem || q.Code == "" {', 'if x.canon == nil || q.Code == "" {')],
 'K14-bounds-high-rounded-down': [('ucum/ucum.go', 'chi, _ = round(phi.Value, ceiling)', 'chi, _ = round(phi.Value, floor)')],
 'K15-ties-round-down': [('ucum/ucum.go', 'up = c > 0 || (c == 0 && q.Bit(0) == 1)', 'up = c > 0')],
 'K16-integer-flag-dropped': [('adr001.go', 'add(Number{Value: d, Integer: integer})', 'add(Number{Value: d})')],
 'K17-open-bound-filled': [('adr001.go', '\tr := Quantity{Range: true, Low: bounds[0], High: bounds[1]}\n', '\tr := Quantity{Range: true, Low: bounds[0], High: bounds[1]}\n\tif r.Low == nil {\n\t\tr.Low = r.High\n\t}\n')],
 'K18-valueless-bound-silenced': [('adr001.go', '\tfor _, reason := range valueless {\n\t\tsink.warn(reason)\n\t}\n', '')],
 'K19-bounds-accept-inverted': [('ucum/ucum.go', 'if plo.Value.Cmp(phi.Value) > 0 {', 'if false {')],
 'K30-oracle-money-without-system': [('generated_quantity_test.go', 'q.Code, q.System = c, oracleCurrencySystem', 'q.Code = c')],
 'K31-oracle-sampled-ignores-factor': [('generated_quantity_test.go', 'values = append(values, d.Mul(factor).Add(origin.Value))', '_ = factor\n\t\t\tvalues = append(values, d.Add(origin.Value))')],
 'K32-oracle-without-unsignedint': [('generated_quantity_test.go', ', "unsignedInt": true', '')],
 'K33-oracle-ignores-comparator': [('generated_quantity_test.go', '\t\tComparator: lv.get(loc + ".comparator"),\n', '')],
 'K34-essence-oracle-ignores-prefix': [('ucum/ucum_test.go', '\t\t\t\t\t\treturn f.Mul(f, pf), baseCode, true', '\t\t\t\t\t\t_ = pf\n\t\t\t\t\t\treturn f, baseCode, true')],
 'K35-binding-system-mixed': [('definitions/packages.go', 'if inc.System == "" || len(inc.ValueSet) > 0 || (system != "" && inc.System != system) {', 'if inc.System == "" || len(inc.ValueSet) > 0 {')],
 # Ronda 1 del review del 003.
 'K51-lone-dimension-not-normalized': [('ucum/ucum.go', '\t\treturn ucum.RatPair{}, false\n\t}\n\treturn p, true\n', '\t\treturn ucum.RatPair{}, false\n\t}\n\tif code == "[degR]" {\n\t\tp.Code = "K1"\n\t}\n\treturn p, true\n')],
 # Decisión del usuario tras la ronda 3: la sintaxis la valida gofhir/ucum.
 # El defecto K49 con el lector sin su control de anotaciones sigue detectado.
 'Z3-K49-with-lenient-reader': [('ucum/ucum.go', '\t\treturn ucum.RatPair{}, false\n\t}\n\treturn p, true\n', '\t\treturn ucum.RatPair{}, false\n\t}\n\tif p.Code == "g.m.s-2" {\n\t\tp.Code = "g{a}1.m.s-2"\n\t}\n\treturn p, true\n'),
   ('ucum/ucum_test.go', 'if !strings.HasSuffix(s, "}") || strings.Count(s, "{") != 1 || strings.Count(s, "}") != 1 {', 'if false {'), ('ucum/ucum_test.go', '\t\ts = s[:i]\n', '\t\ts = s[:i] + s[strings.Index(s, "}")+1:]\n')],
 'K49-force-code-misplaced-annotation': [('ucum/ucum.go', '\t\treturn ucum.RatPair{}, false\n\t}\n\treturn p, true\n', '\t\treturn ucum.RatPair{}, false\n\t}\n\tif p.Code == "g.m.s-2" {\n\t\tp.Code = "g{a}1.m.s-2"\n\t}\n\treturn p, true\n')],
 'K50-force-code-two-annotations': [('ucum/ucum.go', '\t\treturn ucum.RatPair{}, false\n\t}\n\treturn p, true\n', '\t\treturn ucum.RatPair{}, false\n\t}\n\tif p.Code == "g.m.s-2" {\n\t\tp.Code = "g{a}{b}.m.s-2"\n\t}\n\treturn p, true\n')],
 'K48-psi-code-reordered': [('ucum/ucum.go', '\t\treturn ucum.RatPair{}, false\n\t}\n\treturn p, true\n', '\t\treturn ucum.RatPair{}, false\n\t}\n\tif code == "[psi]" {\n\t\tp.Code = "m-1.g.s-2"\n\t}\n\treturn p, true\n')],
 'K47-force-code-malformed': [('ucum/ucum.go', '\t\treturn ucum.RatPair{}, false\n\t}\n\treturn p, true\n', '\t\treturn ucum.RatPair{}, false\n\t}\n\tif p.Code == "g.m.s-2" {\n\t\tp.Code = "g..m.s-2"\n\t}\n\treturn p, true\n')],
 'K36-wrapper-refuses-divisions': [('ucum/ucum.go', '"math/big"', '"math/big"\n\t"strings"'), ('ucum/ucum.go', '\tif code == "" {\n\t\treturn ucum.RatPair{}, false', '\tif code == "" || strings.Contains(code, "/") {\n\t\treturn ucum.RatPair{}, false')],
 'K37-force-code-corrupted': [('ucum/ucum.go', '\t\treturn ucum.RatPair{}, false\n\t}\n\treturn p, true\n', '\t\treturn ucum.RatPair{}, false\n\t}\n\tif p.Code == "g.m.s-2" {\n\t\tp.Code = "bogus"\n\t}\n\treturn p, true\n')],
 'K38-sampled-code-aborts': [('adr001.go', '\t\tif err != nil && codes {\n\t\t\tcontinue\n\t\t}\n', '\t\t_ = codes\n')],
 'K41-exact-keeps-trailing-zeros': [('ucum/ucum.go', '\t\t\tif digit.Sign() != 0 {\n\t\t\t\tbreak', '\t\t\tif digit.Sign() != 0 || true {\n\t\t\t\tbreak')],
 'K42-origin-reason-as-data': [('adr001.go', '\tbase, reason := x.readQuantity(origin)\n\tif reason != "" {\n\t\tsink.warn(reasonSampledNoOrigin)', '\tbase, reason := x.readQuantity(origin)\n\tif reason != "" {\n\t\tsink.warn(reasonSampledNoData)')],
 'K43-oracle-without-sampled-codes': [('generated_test.go', 'lv.sampledCodes = run.v.name == "R5"', 'lv.sampledCodes = false')],
 'K45-force-code-wrong-dimension': [('ucum/ucum.go', '\t\treturn ucum.RatPair{}, false\n\t}\n\treturn p, true\n', '\t\treturn ucum.RatPair{}, false\n\t}\n\tif p.Code == "g.m.s-2" {\n\t\tp.Code = "g.m.s-1"\n\t}\n\treturn p, true\n')],
 'K46-substitute-skips-codes': [('quantity_substitution_test.go', '\t\tif last != "code" && last != "data" {\n\t\t\tcontinue\n\t\t}', '\t\tif last != "data" {\n\t\t\tcontinue\n\t\t}')],
 # Plan 004 §2.4: composites y near. Producción.
 'C1-component-keeps-first-value': [('composite.go', 'add := func(v Value) { components[i] = append(components[i], v) }', 'add := func(v Value) {\n\t\t\t\tif len(components[i]) == 0 {\n\t\t\t\t\tcomponents[i] = append(components[i], v)\n\t\t\t\t}\n\t\t\t}')],
 'C2-components-on-first-element': [('composite.go', 'fhirpath.WithVariable(focusVariable, types.Collection{el})', 'fhirpath.WithVariable(focusVariable, types.Collection{col[0]})')],
 'C3-empty-component-kept': [('composite.go', 'if !slices.ContainsFunc(components, func(vs []Value) bool { return len(vs) == 0 }) {', 'if true {')],
 'C4-components-reversed': [('composite.go', '\t\t\tentries = append(entries, Composite{Components: components})', '\t\t\tslices.Reverse(components)\n\t\t\tentries = append(entries, Composite{Components: components})')],
 'C5-unresolved-as-token': [('composite.go', '\t\tcase !ok:\n\t\t\tdef.reason = fmt.Sprintf("composite component %d: definition not found: %s", i+1, c.Definition)', '\t\tcase !ok:\n\t\t\tcsp.Type = paramToken')],
 'C6-type-from-value': [('composite.go', '\t\t\t\tout, reason := x.value(ctype, v, loc, sink)', '\t\t\t\tct := ctype\n\t\t\t\tif v.Type() == "Quantity" {\n\t\t\t\t\tct = paramQuantity\n\t\t\t\t}\n\t\t\t\tout, reason := x.value(ct, v, loc, sink)')],
 'C7-component-without-model': [('composite.go', 'opts := slices.Clip(x.opts)', 'opts := []fhirpath.EvalOption{}')],
 'C8-resource-is-the-element': [('composite.go', '"slices"', '"slices"\n\t"strings"'), ('composite.go', 'x.cache.Get("%" + focusVariable + ".select(" + c.Expression + ")")', 'x.cache.Get("%" + focusVariable + ".select(" + strings.ReplaceAll(c.Expression, "%resource", "$this") + ")")')],
 'C9-date-without-call-zone': [('composite.go', '\t\t\t\tout, reason := x.value(ctype, v, loc, sink)', '\t\t\t\tout, reason := x.value(ctype, v, time.UTC, sink)')],
 'C10-quantity-without-canonical': [('composite.go', 'quantity:  func(q Quantity) { add(Value{Quantity: &q}) },', 'quantity:  func(q Quantity) { q.Canonical = nil; add(Value{Quantity: &q}) },')],
 'C11-root-sees-contained': [('composite.go', '\tcol, ok := x.evaluate(doc, sp, res)\n\tif !ok {\n\t\treturn\n\t}', '\tcol, ok := x.evaluate(doc, sp, res)\n\tif !ok {\n\t\treturn\n\t}\n\tif ce, err := x.cache.Get("%resource.contained"); err == nil {\n\t\tif more, err := doc.EvaluateWithOptions(ce, x.opts...); err == nil {\n\t\t\tcol = append(col, more...)\n\t\t}\n\t}')],
 'C12-canonical-version-ignored': [('definitions/definitions.go', 'if !ok || (versioned && version != sp.Version) {', 'if !ok || (versioned && version == "x") {')],
 'C13-near-through-float': [('adr001.go', '\treturn decimalOf(raw)\n}', '\td, ok := decimalOf(raw)\n\treturn decimal.NewFromFloat(d.InexactFloat64()), ok\n}')],
 'C14-component-error-keeps-entries': [('composite.go', '\t\t\t\t\tReason: fmt.Sprintf("composite component %d: evaluation error: %v", i+1, err)})\n\t\t\t\treturn', '\t\t\t\t\tReason: fmt.Sprintf("composite component %d: evaluation error: %v", i+1, err)})\n\t\t\t\tcontinue')],
 'C15-near-by-shape': [('adr001.go', 'if !ok || o.ElementPath() != elementPosition {', 'if !ok {')],
 'C16-unresolved-only-at-extract': [('composite.go', '\t\tif def.reason != "" {\n\t\t\tx.unsupport(sp, "", def.reason)\n\t\t}\n\t}\n}', '\t}\n}')],
 # Plan 004 §2.4: el oráculo de los generados.
 'C20-oracle-drops-first-element': [('generated_composite_test.go', '\tfor i := range elements {\n\t\ttuples[i] = make([][]string, len(sp.Components))', '\tfor i := range elements {\n\t\tif i == 0 {\n\t\t\tcontinue\n\t\t}\n\t\ttuples[i] = make([][]string, len(sp.Components))')],
 'C21-oracle-fixed-focus': [('generated_composite_test.go', 'eval(fmt.Sprintf("(%s)[%d].select(%s)", sp.Expression, i, c.Expression))', 'eval(fmt.Sprintf("(%s)[%d].select(%s)", sp.Expression, 0*i, c.Expression))')],
 'C22-oracle-mixes-siblings': [('generated_composite_test.go', 'eval(fmt.Sprintf("(%s)[%d].select(%s)", sp.Expression, i, c.Expression))', 'eval(fmt.Sprintf("(%s)[%d].select(%s)", sp.Expression, (i+ci)%len(elements), c.Expression))')],
 'C23-oracle-first-union-branch': [('generated_composite_test.go', '\telements, err := eval(sp.Expression)', '\telements, err := eval(strings.Split(sp.Expression, " | ")[0])')],
 # Plan 004 §2.1: cada clase del diferencial sin su prueba.
 'C42-one-component-on-next-element': [('composite.go', '\tfor _, el := range col {', '\tfor k, el := range col {'), ('composite.go', '\t\t\tvals, err := doc.EvaluateWithOptions(expr, elOpts...)', '\t\t\tuse := elOpts\n\t\t\tif i == 1 && k+1 < len(col) {\n\t\t\t\tuse = append(slices.Clip(opts), fhirpath.WithVariable(focusVariable, types.Collection{col[k+1]}))\n\t\t\t}\n\t\t\tvals, err := doc.EvaluateWithOptions(expr, use...)')],
 'C43-component-error-drops-warnings': [('composite.go', '\t\t\t\tres.Warnings = append(res.Warnings, warnings...)\n\t\t\t\tres.Warnings = append(res.Warnings, Warning{', '\t\t\t\tres.Warnings = append(res.Warnings, Warning{')],
 'C48-oracle-leaves-unchecked': [('generated_composite_test.go', '\tif problem := lv.missedLeaves(elementLocs, valueLocs, paths); problem != "" {', '\tif problem := ""; problem != "" {')],
 'C49-oracle-no-static-paths': [('generated_composite_test.go', '\t\tpaths[ci] = componentPaths(c.Expression)\n', '\t\tpaths[ci] = componentPaths(c.Expression)[:0]\n')],
 'C50-oracle-type-filter-ignored': [('generated_composite_test.go', '\t\treturn strings.EqualFold(last[len(name):], p.typ) && unicode.IsUpper(rune(last[len(name)]))', '\t\treturn unicode.IsUpper(rune(last[len(name)]))')],
 'C51-oracle-value-anywhere': [('generated_composite_test.go', '\t\tif under(n.Location, element) {\n\t\t\tout = append(out, n.Location)', '\t\tif true {\n\t\t\tout = append(out, n.Location)')],
 # Plan 004 §6.4: las correcciones de la ronda 2 del review.
 'C54-oracle-missing-elements-unchecked': [('generated_composite_test.go', '\tif problem := lv.missedElements(sp.Expression, elementLocs, paths); problem != "" {', '\tif problem := ""; problem != "" {')],
 'C58-oracle-object-anywhere': [('generated_composite_test.go', '\t\tif under(o.Location(), element) && lv.hasUnder(o.Location()) {', '\t\tif lv.hasUnder(o.Location()) {')],
 # Plan 004 §7: la relación de composición, la unión de FHIRPath y la
 # evidencia de RootIndex.
 'C59-relation-fixed-element': [('composite_relation_test.go', 'Expression: fmt.Sprintf("(%s)[%d].select(%s)", expr, k, sel)', 'Expression: fmt.Sprintf("(%s)[%d].select(%s)", expr, 0*k, sel)')],
 'C60-relation-as-set': [('composite_relation_test.go', '\textra, missing := multisetDiff(gotKeys, wantKeys)', '\tslices.Sort(gotKeys)\n\tslices.Sort(wantKeys)\n\textra, missing := multisetDiff(slices.Compact(gotKeys), slices.Compact(wantKeys))'), ('composite_relation_test.go', '"fmt"\n\t"strings"', '"fmt"\n\t"slices"\n\t"strings"')],
 'C61-key-without-text': [('generated_composite_test.go', '\t\treturn entryKey(*v.Token)', '\t\tt := *v.Token\n\t\tt.Text = ""\n\t\treturn entryKey(t)')],
 'C62-synthetic-type-of-first-component': [('composite_relation_test.go', 'Code: syntheticCode(k, s), Type: types[s],', 'Code: syntheticCode(k, s), Type: types[0],')],
 'C63-relation-compile-error-ignored': [('composite_relation_test.go', '\t\tif u.ValueType == "" {', '\t\tif u.ValueType == "" && false {')],
 'C64-relation-evaluation-error-ignored': [('composite_relation_test.go', 'if strings.HasPrefix(w.Reason, "evaluation error") {', 'if strings.HasPrefix(w.Reason, "evaluation error") && false {')],
 'C65-relation-and-composite-empty': [('extractor.go', '\texpr, err := x.cache.Get(sp.Expression)\n\tif err != nil {\n\t\tx.unsupport(sp, "", "expression does not compile: "+err.Error())\n\t\treturn nil, false\n\t}', '\texpr, err := x.cache.Get(sp.Expression)\n\tif err != nil {\n\t\tx.unsupport(sp, "", "expression does not compile: "+err.Error())\n\t\treturn nil, false\n\t}\n\tif sp.Type == paramComposite || strings.Contains(sp.Expression, "].select(") {\n\t\treturn nil, false\n\t}'), ('extractor.go', '"fmt"\n', '"fmt"\n\t"strings"\n')],
 'C66-shape-unchecked': [('composite_relation_test.go', '\tif n != 1 {\n\t\treturn fmt.Sprintf("a value with %d variants", n)\n\t}\n\treturn quantityShapeProblem(v.Quantity)', '\treturn ""')],
 'C67-range-with-value-in-composite': [('composite.go', 'quantity:  func(q Quantity) { add(Value{Quantity: &q}) },', 'quantity: func(q Quantity) {\n\t\t\t\t\tif q.Range && q.Low != nil {\n\t\t\t\t\t\tq.Value = q.Low.Value\n\t\t\t\t\t}\n\t\t\t\t\tadd(Value{Quantity: &q})\n\t\t\t\t},')],
 'C68-range-with-value-in-simple': [('extractor.go', '\t\tquantity:  func(q Quantity) { res.Index.addQuantity(sp.Code, q) },', '\t\tquantity: func(q Quantity) {\n\t\t\tif q.Range && q.Low != nil {\n\t\t\t\tq.Value = q.Low.Value\n\t\t\t}\n\t\t\tres.Index.addQuantity(sp.Code, q)\n\t\t},')],
 'C69-unresolved-element-not-skipped': [('composite.go', '\t\tif el.Type() == typeUnresolved {\n\t\t\twarn(sp.Expression,', '\t\tif el.Type() == typeUnresolved && false {\n\t\t\twarn(sp.Expression,')],
 'C89-required-skips-codings': [('source_rules_test.go', '\tif hasIndexableCoding(o.obj) {\n\t\treturn false\n\t}\n\tif typ', '\tif o.key == "coding" || hasIndexableCoding(o.obj) {\n\t\treturn false\n\t}\n\tif typ')],
 'E15-string-child-typed-by-shape': [('adr001.go', 'val.GetCollectionWithType(name, typeString)', 'val.GetCollection(name)')],
 'C90-identifier-text-not-required': [('source_rules_test.go', '\tif typ, ok := o.obj["type"].(map[string]any); ok && str(typ, "text") != "" {\n\t\treturn true', '\tif typ, ok := o.obj["type"].(map[string]any); ok && str(typ, "text") != "" && false {\n\t\treturn true')],
 'C91-resource-not-required': [('source_rules_test.go', 'if rt := str(o.obj, "resourceType"); rt != "" && (o.isResource == nil || o.isResource(rt)) {', 'if false {')],
 'C71-union-at-least-one': [('generated_composite_test.go', '\t\t\tif n != 1 {', '\t\t\tif n == 0 {')],
 'C72-union-equality-by-text': [('union_equality_test.go', '\t\treturn err1 == nil && err2 == nil && da.Equal(db)', '\t\treturn err1 == nil && err2 == nil && da.Equal(db) && a.value == b.value')],
 'C73-union-everything-equal': [('union_equality_test.go', '\tif len(a) != len(b) {\n\t\treturn false\n\t}', '\tif true {\n\t\treturn true\n\t}')],
 'C74-union-dates-by-text': [('union_equality_test.go', '\t\treturn dateTimeEqual(a.value, b.value)', '\t\treturn a.value == b.value')],
 'C75-selected-outside-expected': [('generated_composite_test.go', '\t\tif el != "" && !slices.Contains(expected, el) {', '\t\tif el != "" && !slices.Contains(expected, el) && false {')],
 'C76-coverage-ignores-variables': [('generated_composite_test.go', '\t\t\tskipped = append(skipped, b+": reads a variable")\n', '')],
 'S1-unsupported-excuses-admitted-type': [('source_completeness_test.go', '		if r.valueless || !indexableFor(c.model, c.sp.Type, r.typ) {', '		if r.valueless || !indexableFor(c.model, c.sp.Type, r.typ) || (c.reported != nil && c.reported(r.typ)) {')],
 'S2-warning-excuses-any-source': [('source_completeness_test.go', '		if required && !(invalidSource(c, n) && warned(n.result)) {', '		if required && !warned(n.result) {')],
 'S3-every-source-is-invalid': [('source_completeness_test.go', '	if c.sp.Type != "reference" {\n\t\treturn false\n\t}\n\ttext, rtype := "", ""', '	if false {\n\t\treturn false\n\t}\n\ttext, rtype := "", ""')],
 'S4-matching-greedy': [('source_completeness_test.go', '			if owner[i] < 0 || try(owner[i], seen) {', '			if owner[i] < 0 {')],
 'S5-normalized-unchecked': [('source_completeness_test.go', ' && s.Normalized == oracleNormalize(s.Exact)', '')],
 'S6-values-without-source-accepted': [('source_completeness_test.go', '	for _, r := range unpaired(rows, valid, func(r T, n rawNode) bool { return matches(n, r) }) {', '	for _, r := range unpaired(rows[:0], valid, func(r T, n rawNode) bool { return matches(n, r) }) {')],
 'S7-sources-without-value-accepted': [('source_completeness_test.go', '	for _, n := range unpaired(want, rows, matches) {', '	for _, n := range unpaired(want[:0], rows, matches) {')],
 'S8-unreported-type-accepted': [('source_completeness_test.go', '		if !indexableFor(c.model, c.sp.Type, r.typ) && !(c.reported != nil && c.reported(r.typ)) && !warned(i) {', '		if false && !indexableFor(c.model, c.sp.Type, r.typ) && !warned(i) {')],
 'S9-day-dates-shifted-a-year': [('adr001.go', '	return DateRange{Start: s.start, End: s.end, Precision: m.precision}, true\n}', '	if m.precision == PrecisionDay {\n\t\ts.start, s.end = s.start.AddDate(1, 0, 0), s.end.AddDate(1, 0, 0)\n\t}\n\treturn DateRange{Start: s.start, End: s.end, Precision: m.precision}, true\n}')],
 'S10-values-ignore-surplus-entries': [('source_values_test.go', '	for _, x := range extra {\n\t\tproblems = append(problems, "an entry the specification does not give: "+x)\n\t}\n', '	_ = extra\n')],
 'S11-values-ignore-missing-entries': [('source_values_test.go', '	for _, x := range missing {\n\t\tproblems = append(problems, "an entry the specification gives and searchindex lacks: "+x)\n\t}\n', '	_ = missing\n')],
 'S12-canonical-read-as-literal': [('adr001.go', '\t\t\tadd(Reference{Kind: KindCanonical, URL: url, Version: version})', '\t\t\t_ = url\n\t\t\t_ = version\n\t\t\tadd(x.parse(val.Value()))')],
 'S13-oracle-accepts-both-primitive-readings': [('source_rules_test.go', '\t\tif o.canonical {\n\t\t\treturn []searchindex.Reference{{Kind: searchindex.KindCanonical, URL: url, Version: version}}\n\t\t}\n\t\treturn []searchindex.Reference{readReference(text, "", isResource)}', '\t\treturn []searchindex.Reference{{Kind: searchindex.KindCanonical, URL: url, Version: version}, readReference(text, "", isResource)}')],
 'S14-oracle-requires-any-identifier-property': [('source_rules_test.go', 'str(o.obj, "reference") != "" || str(id, "system") != "" || str(id, "value") != ""', 'str(o.obj, "reference") != "" || len(id) > 0')],
 'S15-oracle-requires-token-from-contactpoint-system': [('source_rules_test.go', 'return str(o.obj, "value") != ""\n\t}\n\tif hasIndexableCoding', 'return str(o.obj, "value") != "" || str(o.obj, "system") != ""\n\t}\n\tif hasIndexableCoding')],
 'S16-oracle-coding-without-key-takes-inherited-text': [('source_rules_test.go', '\t\tif o.key == "coding" {\n\t\t\treturn t.Display != ""\n\t\t}\n', '')],
 'S17-oracle-requires-token-from-reference-part': [('source_rules_test.go', '\tif o.key == "reference" {\n\t\treturn false // el reference de un CodeableReference no da token\n\t}\n', '')],
 'S18-oracle-accepts-token-from-reference-part': [('source_rules_test.go', '\tif o.key == "reference" {\n\t\t// El reference de un CodeableReference no es un token: solo su\n\t\t// concept lo es (§3.1.1.4.10 y §3.1.1.4.12).\n\t\treturn false\n\t}\n', '')],
 'S19-oracle-requires-nonempty-base-segments': [('source_rules_test.go', '(?:/[^/?#]*)*/)?([A-Z]', '(?:/[^/?#]+)*/)?([A-Z]')],
 # Plan 005: concurrencia de Extract (se detectan con -race, RACE_ORACLES), contrato de LoadPackages y guardián de la regla 5.
 'A1-unsupported-write-without-lock': [('extractor.go', '\tx.mu.Lock()\n\tdefer x.mu.Unlock()\n\tif _, seen := x.unsupported[k]; !seen {', '\tif _, seen := x.unsupported[k]; !seen {')],
 'A2-unsupported-read-without-lock': [('extractor.go', '\tx.mu.Lock()\n\tout := make([]Unsupported, 0, len(x.unsupported))\n\tfor _, u := range x.unsupported {\n\t\tu.URLs = slices.Clone(u.URLs)\n\t\tu.ResourceTypes = slices.Clone(u.ResourceTypes)\n\t\tout = append(out, u)\n\t}\n\tx.mu.Unlock()', '\tout := make([]Unsupported, 0, len(x.unsupported))\n\tfor _, u := range x.unsupported {\n\t\tu.URLs = slices.Clone(u.URLs)\n\t\tu.ResourceTypes = slices.Clone(u.ResourceTypes)\n\t\tout = append(out, u)\n\t}')],
 'A3-extract-writes-shared-zone': [('extractor.go', 'type unsupportedKey struct{ param, urls, url, valueType string }', 'var lastZone *time.Location\n\ntype unsupportedKey struct{ param, urls, url, valueType string }'),
   ('extractor.go', '	if !json.Valid(resource) {', '	lastZone = loc\n	if !json.Valid(resource) {')],
 'A4-resolver-counts-calls': [('extractor.go', 'type resolver struct{ isResource func(string) bool }', 'type resolver struct {\n\tisResource func(string) bool\n\tcalls      int\n}'),
   ('extractor.go', '	ref := ParseReference(reference, r.isResource)\n	if ref.Type == "" {', '	r.calls++\n	ref := ParseReference(reference, r.isResource)\n	if ref.Type == "" {')],
 'A5-canonicalizer-counts-calls': [('ucum/ucum.go', 'type Canonicalizer struct {\n\tsvc ucum.ExactService\n}', 'type Canonicalizer struct {\n\tsvc   ucum.ExactService\n\tcalls int\n}'),
   ('ucum/ucum.go', '	if code == "" {\n		return ucum.RatPair{}, false\n	}\n	p, err := c.svc.CanonicalRat', '	c.calls++\n	if code == "" {\n		return ucum.RatPair{}, false\n	}\n	p, err := c.svc.CanonicalRat')],
 'L1-packages-version-unchecked': [('definitions/packages.go', '		} else if err := core.accepts(m); err != nil {', '		} else if err := core.accepts(m); err != nil && false {')],
 'L2-package-without-fhirversions-accepted': [('definitions/packages.go', '	return fmt.Errorf("%s does not declare fhirVersions and is not of the family of the core %s", o.id(), m.id())', '	return nil')],
 'L3-duplicate-keeps-first': [('definitions/packages.go', 'return win.rep, overrides, nil', 'return groups[0].rep, overrides, nil')],
 'L4-duplicate-keeps-last': [('definitions/packages.go', 'return win.rep, overrides, nil', 'return groups[len(groups)-1].rep, overrides, nil')],
 'L5-status-order-reversed': [('definitions/packages.go', '\t\tif statusRank(g.rep.status) == maxRank {\n\t\t\ttop = append', '\t\tif statusRank(g.rep.status) != maxRank {\n\t\t\ttop = append')],
 'L6-release-below-prerelease': [('definitions/packages.go', '	case pa == "":\n		return 1, true', '	case pa == "":\n		return -1, true')],
 'L7-tie-picks-silently': [('definitions/packages.go', '\tif same {', '\tif same && false {'), ('definitions/packages.go', '; c == 0 {\n\t\t\t\treturn candidate{}', '; c == 0 && false {\n\t\t\t\treturn candidate{}')],
 'L8-identical-ignores-status': [('definitions/packages.go', 'if g.rep.status == c.status && g.rep.experimental == c.experimental && reflect.DeepEqual', 'if g.rep.experimental == c.experimental && reflect.DeepEqual')],
 'L9-overrides-not-listed': [('definitions/packages.go', 'd.Overrides = append(d.Overrides, overrides...)', '_ = overrides')],
 'L10-core-without-fhirversions-has-no-version': [('definitions/packages.go', '	case m.isCore():\n		return m.version', '	case m.isCore():\n		return ""')],
 'L11-series-compares-full-version': [('definitions/packages.go', '	return parts[0] + "." + parts[1]', '	return v')],
 'L12-semver-compared-as-text': [('definitions/packages.go', '\tif c := cmp.Compare(len(a), len(b)); c != 0 {\n\t\treturn c\n\t}\n\treturn strings.Compare(a, b)', '\treturn strings.Compare(a, b)')],
 'L13-non-semver-versions-compared': [('definitions/packages.go', '	if ma == nil || mb == nil {\n		return 0, false\n	}', '	if ma == nil || mb == nil {\n		return strings.Compare(a, b), true\n	}')],
 'L14-tie-checked-pairwise-in-read-order': [('definitions/packages.go', '\tmaxRank := 0\n', '\tif len(groups) > 1 && groups[0].rep.status == groups[1].rep.status && groups[0].rep.sp.Version == groups[1].rep.sp.Version {\n\t\treturn candidate{}, nil, fmt.Errorf("pairwise tie %s", url)\n\t}\n\tmaxRank := 0\n')],
 'L15-semver-accepts-leading-zeros': [('definitions/packages.go', 'semverNum = `0|[1-9][0-9]*`', 'semverNum = `[0-9]+`'), ('definitions/packages.go', 'semverPre = `(?:0|[1-9][0-9]*|[0-9]*[A-Za-z-][0-9A-Za-z-]*)`', 'semverPre = `(?:[0-9A-Za-z-]+)`')],
 'L16-semver-compares-truncated-uint64': [('definitions/packages.go', '\tif c := cmp.Compare(len(a), len(b)); c != 0 {\n\t\treturn c\n\t}\n\treturn strings.Compare(a, b)', '\tx, _ := strconv.ParseUint(a, 10, 64)\n\ty, _ := strconv.ParseUint(b, 10, 64)\n\treturn cmp.Compare(x, y)'), ('definitions/packages.go', '\t"sort"\n', '\t"sort"\n\t"strconv"\n')],
 'L17-identical-representative-by-lowest-id': [('definitions/packages.go', '\t\tif cands[i].first != cands[j].first {\n\t\t\treturn cands[i].first\n\t\t}\n', '')],
 'L18-identical-losers-not-recorded': [('definitions/packages.go', '\t\t\t} else {\n\t\t\t\tdrop(o, step)\n\t\t\t}', '\t\t\t} else {\n\t\t\t\t_ = step\n\t\t\t}')],
 'L19-overrides-not-sorted-by-dropped': [('definitions/packages.go', '\t\tif overrides[i].Dropped != overrides[j].Dropped {\n\t\t\treturn overrides[i].Dropped < overrides[j].Dropped\n\t\t}\n', '')],
 'J1-fhir-name-outside-adr001-root': [('reference.go', 'import "strings"', 'import "strings"\n\nvar _ = "Patient.birthDate"')],
 'J2-fhir-name-outside-adr001-ucum': [('ucum/ucum.go', '// Canonicalizer implementa', 'var _ = "Observation.value"\n\n// Canonicalizer implementa')],
 'J3-guard-skips-json-prefixed-literals': [('fhirnames_test.go', '\t\tif !allowed[l.lit] {\n\t\t\tout = append(out, l)', '\t\tif !allowed[l.lit] && !strings.HasPrefix(l.lit, "`json:") {\n\t\t\tout = append(out, l)')],
 # Plan 006 (ADR-009): conflictos de SearchParameter con el mismo tipo y código.
 'M1-first-wins': [(D, '	if sel != nil {\n		if sel.ambiguous {', '	if true {\n		return &cands[0], searchindex.ConflictClosestBase\n	}\n	if sel != nil {\n		if sel.ambiguous {')],
 'M2-experimental-inverted': [(D, '		if !s.experimental[c.sp.URL] {', '		if s.experimental[c.sp.URL] {')],
 'M3-experimental-reads-status': [('definitions/packages.go', '		if c.experimental {\n			d.Experimental', '		if c.status != "active" {\n			d.Experimental')],
 'M4-experimental-when-all-are': [(D, '	if len(rest) == 0 {\n		rest = cands\n	}', '	if len(rest) == 0 {\n		return nil, searchindex.ConflictUnresolved\n	}')],
 'M5-absent-experimental-is-true': [('definitions/packages.go', 'Experimental bool   `json:"experimental"`', 'Experimental *bool  `json:"experimental"`'), ('definitions/packages.go', 'status: sp.Status, experimental: sp.Experimental})', 'status: sp.Status, experimental: sp.Experimental == nil || *sp.Experimental})')],
 'M6-closest-before-select': [(D, '	if sel != nil {\n		if sel.ambiguous {', '	if i := uniqueNearest(cands); i >= 0 {\n		return &cands[i], searchindex.ConflictClosestBase\n	}\n	if sel != nil {\n		if sel.ambiguous {'), (D, '// decide aplica las reglas', UNIQUE + '\n// decide aplica las reglas')],
 'M7-closest-before-experimental': [(D, '	// R1: los experimental: true pierden', '	if i := uniqueNearest(cands); i >= 0 {\n		return &cands[i], searchindex.ConflictClosestBase\n	}\n	// R1: los experimental: true pierden'), (D, '// decide aplica las reglas', UNIQUE + '\n// decide aplica las reglas')],
 'M8-without-closest': [(D, '	if len(at) == 1 {', '	if len(at) == 1 && false {')],
 'M9-closest-only-exact-type': [(D, '	if len(at) == 1 {', '	if len(at) == 1 && near == 0 {')],
 'M10-experimental-not-serialized': [('definitions/packages.go', 'Experimental []string `json:"experimental,omitempty"`', 'Experimental []string `json:"-"`')],
 'M11-selection-diagnostic-is-error': [(D, '	return fromData(d, opts.Select)\n}', '	set, err := fromData(d, opts.Select)\n	if err == nil {\n		for _, r := range set.selections {\n			if !r.Applied {\n				return nil, fmt.Errorf("definitions: selection %s %s: %s", r.Type, r.URL, r.Diagnostic)\n			}\n		}\n	}\n	return set, err\n}')],
 'M12-select-ignored': [(D, '	if sel != nil {\n		if sel.ambiguous {', '	if sel != nil && false {\n		if sel.ambiguous {')],
 'M13-select-first-base-only': [(D, 'func(b string) bool { return slices.Contains(sp.Base, b) })', 'func(b string) bool { return b == sp.Base[0] })')],
 'M14-select-accepts-missing-url': [(D, '		case !found:', '		case !found && false:')],
 'M15-select-accepts-type-it-does-not-apply-to': [(D, '		case !slices.ContainsFunc(s.baseChain(x.Type)', '		case false && !slices.ContainsFunc(s.baseChain(x.Type)')],
 'M16-loser-removed-from-byurl': [('definitions/definitions.go', '	sort.SliceStable(s.conflicts, func(i, j int) bool {', '	for _, c := range s.conflicts {\n		for _, u := range c.URLs {\n			if u != c.Winner {\n				delete(s.byURL, u)\n			}\n		}\n	}\n	sort.SliceStable(s.conflicts, func(i, j int) bool {')],
 'M17-conflicts-unsorted': [('definitions/definitions.go', '	sort.SliceStable(s.conflicts, func(i, j int) bool {\n		a, b := s.conflicts[i], s.conflicts[j]\n		if a.ResourceType != b.ResourceType {\n			return a.ResourceType < b.ResourceType\n		}\n		return a.Code < b.Code\n	})\n', '	_ = sort.Strings\n')],
 'M18-new-without-conflict-channel': [('extractor.go', '	x.checkConflicts()\n', '')],
 'M19-conflict-key-without-urls': [('extractor.go', 'urls: fmt.Sprintf("%q", urls)}', 'urls: ""}')],
 'M20-conflict-key-per-type': [('extractor.go', 'k := unsupportedKey{param: c.Code, urls: fmt.Sprintf("%q", urls)}', 'k := unsupportedKey{param: c.Code, urls: fmt.Sprintf("%q", urls), url: c.ResourceType}')],
 'M21-unsupported-order-ignores-urls': [('extractor.go', '		return slices.Compare(out[i].URLs, out[j].URLs) < 0', '		return false')],
 'M22-resolved-conflicts-in-unsupported': [('extractor.go', '		if c.Rule != ConflictUnresolved {\n			continue\n		}\n', '')],
 'M23-ambiguous-selection-picks-first': [(D, '		if sel.ambiguous {\n			return nil, searchindex.ConflictUnresolved\n		}', '		if sel.ambiguous && false {\n			return nil, searchindex.ConflictUnresolved\n		}')],
 'M24-abstract-types-are-concrete': [(D, '		if !slices.Contains(abstract, t) {', '		if true {')],
 'M25-abstract-not-serialized': [('definitions/packages.go', 'Abstract []string `json:"abstract,omitempty"`', 'Abstract []string `json:"-"`')],
 'M26-experimental-ignored-by-identical-check': [('definitions/packages.go', 'g.rep.experimental == c.experimental && reflect.DeepEqual', 'reflect.DeepEqual')],
 'M27-selection-results-unsorted': [(D, '	sort.SliceStable(results, func(i, j int) bool {', '	sort.SliceStable(results, func(i, j int) bool {\n		if true {\n			return false\n		}')],
 'M28-conflicts-share-urls': [(D, '		c.URLs = slices.Clone(c.URLs)\n', '')],
 'M29-unresolved-keeps-first-candidate': [(D, '		if win != nil {\n			c.Winner = win.sp.URL\n			params = append(params, win.sp)\n		}', '		if win != nil {\n			c.Winner = win.sp.URL\n			params = append(params, win.sp)\n		} else {\n			params = append(params, cands[0].sp)\n		}')],
 'M30-select-version-ignored': [(D, '		sp, found := s.SearchParameterByURL(x.URL)', '		sp, found := s.SearchParameterByURL(strings.SplitN(x.URL, "|", 2)[0])')],
 'M31-unresolved-for-ambiguous-selection-resolved-by-rules': [(D, '		case c.url != v.url:\n			c.ambiguous = true', '		case c.url != v.url:\n			c.ambiguous = false')],
 'M32-selection-valid-for-abstract-type': [(D, '		case !concrete[x.Type]:', '		case false:')],
 'M33-equal-ignores-effective-resolution': [('definitions/definitions.go', '		reflect.DeepEqual(s.experimental, o.experimental) &&\n		slices.Equal(s.concrete, o.concrete) &&\n		reflect.DeepEqual(s.params, o.params) &&\n		reflect.DeepEqual(s.conflicts, o.conflicts) &&\n		reflect.DeepEqual(s.selections, o.selections)', '		reflect.DeepEqual(s.experimental, o.experimental)')],
 'M34-unsupported-shares-urls': [('extractor.go', '		u.URLs = slices.Clone(u.URLs)\n', '')],
 'M35-unsupported-shares-resource-types': [('extractor.go', '		u.ResourceTypes = slices.Clone(u.ResourceTypes)\n', '')],
 # Plan 007: la comprobación de los ADR (adr_check_test.go): sección, citas, inventario de tests y targets.
 'V1-section-runs-to-the-end': [('adr_check_test.go', 'lines[i].level >= 1 && lines[i].level <= 2', 'false')],
 'V2-level-one-does-not-end-the-section': [('adr_check_test.go', 'lines[i].level >= 1 && lines[i].level <= 2', 'lines[i].level == 2')],
 'V3-level-three-ends-the-section': [('adr_check_test.go', 'lines[i].level >= 1 && lines[i].level <= 2', 'lines[i].level >= 1 && lines[i].level <= 3')],
 'V4-backtick-fence-never-closes': [('adr_check_test.go', 'if indent <= 3 && closesFence(rest, openCh, openN) {', "if indent <= 3 && openCh != '`' && closesFence(rest, openCh, openN) {")],
 'V5-tilde-fence-never-closes': [('adr_check_test.go', 'if indent <= 3 && closesFence(rest, openCh, openN) {', "if indent <= 3 && openCh != '~' && closesFence(rest, openCh, openN) {")],
 'V6-shorter-line-closes-the-fence': [('adr_check_test.go', 'return k >= n && strings.TrimSpace(s[k:]) == ""', 'return k >= 3 && strings.TrimSpace(s[k:]) == ""')],
 'V7-longer-line-does-not-close-the-fence': [('adr_check_test.go', 'return k >= n && strings.TrimSpace(s[k:]) == ""', 'return k == n && strings.TrimSpace(s[k:]) == ""')],
 'V8-closing-char-ignored': [('adr_check_test.go', 'return k >= n && strings.TrimSpace(s[k:]) == ""', 'return k >= n && strings.TrimSpace(s[k:]) == "" || strings.Trim(s, "`~") == "" && len(s) >= n')],
 'V9-tilde-fence-not-opened': [('adr_check_test.go', 'if s == "" || (s[0] != \'`\' && s[0] != \'~\') {', 'if s == "" || s[0] != \'`\' {')],
 'V10-backtick-fence-not-opened': [('adr_check_test.go', 'if s == "" || (s[0] != \'`\' && s[0] != \'~\') {', 'if s == "" || s[0] != \'~\' {')],
 'V11-four-spaces-still-open-fences': [('adr_check_test.go', 'case indent >= 4:', 'case indent >= 5:')],
 'V12-setext-accepted': [('adr_check_test.go', '} else if prevText && isSetextUnderline(rest) {', '} else if false && prevText && isSetextUnderline(rest) {')],
 'V13-thematic-break-is-setext': [('adr_check_test.go', '} else if prevText && isSetextUnderline(rest) {', '} else if (prevText || true) && isSetextUnderline(rest) {')],
 'V14-setext-equals-accepted': [('adr_check_test.go', "(s[0] != '=' && s[0] != '-')", "s[0] != '-'")],
 'V15-crlf-not-normalized-in-adr': [('adr_check_test.go', 'text := strings.ReplaceAll(string(b), "\\r\\n", "\\n")', 'text := string(b)')],
 'V16-heading-prefix-matches': [('adr_check_test.go', 'l.title != adrSectionName', '!strings.HasPrefix(l.title, adrSectionName)')],
 'V17-level-three-is-the-section': [('adr_check_test.go', 'l.level != 2 ||', 'l.level < 2 ||')],
 'V18-repeated-section-accepted': [('adr_check_test.go', 'if start >= 0 {\n\t\t\treturn nil, fmt.Errorf("repeated', 'if false {\n\t\t\treturn nil, fmt.Errorf("repeated')],
 'V19-closing-hashes-kept': [('adr_check_test.go', 'title = strings.TrimSpace(trimmed)', '_ = trimmed')],
 'V20-heading-needs-no-space': [('adr_check_test.go', "(level < len(s) && s[level] != ' ' && s[level] != '\\t')", 'false')],
 'V21-fenced-lines-are-read': [('adr_check_test.go', 'if l.fence {\n\t\t\t\tcontinue\n\t\t\t}', '')],
 'V22-missing-status-accepted': [('adr_check_test.go', 'if adrStatus.FindStringSubmatch(text) == nil {', 'if false {')],
 'V23-empty-section-accepted': [('adr_check_test.go', 'if len(cites) == 0 {', 'if false {')],
 'V24-names-read-from-prose': [('adr_check_test.go', 'for _, span := range codeSpans(l.text) {', 'for _, span := range append(codeSpans(l.text), strings.Fields(l.text)...) {')],
 'V25-subtest-path-accepted': [('adr_check_test.go', '`^(Test|Fuzz)[A-Za-z0-9_]*\\*?$`', '`^(Test|Fuzz)[A-Za-z0-9_/]*\\*?$`')],
 'V26-benchmark-and-example-accepted': [('adr_check_test.go', '`^(Test|Fuzz)[A-Za-z0-9_]*\\*?$`', '`^(Test|Fuzz|Benchmark|Example)[A-Za-z0-9_]*\\*?$`'), ('adr_check_test.go', 'if (p == "Test" || p == "Fuzz") && adrTestCite.MatchString(span) {', 'if adrTestCite.MatchString(span) {')],
 'V27-benchmark-ignored': [('adr_check_test.go', '[]string{"Test", "Fuzz", "Benchmark", "Example"}', '[]string{"Test", "Fuzz", "Example"}')],
 'V28-example-ignored': [('adr_check_test.go', '[]string{"Test", "Fuzz", "Benchmark", "Example"}', '[]string{"Test", "Fuzz", "Benchmark"}')],
 'V29-malformed-span-ignored': [('adr_check_test.go', 'return "", fmt.Sprintf("`%s` is not a citation: use `TestX`, `FuzzX` or `TestX*`", span)', 'return "", ""')],
 'V30-prefix-without-star-suffices': [('adr_check_test.go', '\tif !set[cite] {', '\tif !set[cite] && !prefixExists(set, cite) {'), ('adr_check_test.go', '// isTestName sigue', 'func prefixExists(set map[string]bool, prefix string) bool {\n\tfor name := range set {\n\t\tif strings.HasPrefix(name, prefix) {\n\t\t\treturn true\n\t\t}\n\t}\n\treturn false\n}\n\n// isTestName sigue')],
 'V31-family-without-star-needs-no-match': [('adr_check_test.go', '\t\treturn fmt.Sprintf("`%s` matches no function that go test runs", cite)', '\t\treturn ""')],
 'V33-span-spaces-kept': [('adr_check_test.go', 'content = content[1 : len(content)-1]', '_ = content')],
 'V34-testdata-walked': [('adr_check_test.go', 'n == "testdata" || ', '')],
 'V35-vendor-walked': [('adr_check_test.go', 'n == "vendor" || ', '')],
 'V36-dot-dirs-walked': [('adr_check_test.go', 'strings.HasPrefix(n, ".") || ', '')],
 'V37-underscore-dirs-walked': [('adr_check_test.go', ' || strings.HasPrefix(n, "_")', '')],
 'V38-root-skipped-by-its-name': [('adr_check_test.go', 'p != root && (n ==', '(n ==')],
 'V39-unrun-tags-included': [('adr_check_test.go', 'build.Default.ImportDir(p, 0)', 'func() (*build.Package, error) { c := build.Default; c.BuildTags = []string{"integration"}; return c.ImportDir(p, 0) }()')],
 'V40-hl7-tag-read-again': [('adr_check_test.go', 'build.Default.ImportDir(p, 0)', 'func() (*build.Package, error) { c := build.Default; c.BuildTags = []string{"hl7"}; return c.ImportDir(p, 0) }()')],
 'V41-all-files-selected': [('adr_check_test.go', 'build.Default.ImportDir(p, 0)', 'func() (*build.Package, error) { c := build.Default; c.UseAllFiles = true; return c.ImportDir(p, 0) }()')],
 'V42-non-test-files-read': [('adr_check_test.go', 'append(append([]string{}, pkg.TestGoFiles...), pkg.XTestGoFiles...)', 'append(append(append([]string{}, pkg.GoFiles...), pkg.TestGoFiles...), pkg.XTestGoFiles...)')],
 'V43-receiver-not-checked': [('adr_check_test.go', 'fn.Recv != nil ||', '')],
 'V44-type-parameters-not-checked': [('adr_check_test.go', ' || (fn.Type.TypeParams != nil && len(fn.Type.TypeParams.List) > 0)', '')],
 'V45-parameter-count-not-checked': [('adr_check_test.go', 'len(params.List) != 1 ||', '')],
 'V46-names-per-parameter-not-checked': [('adr_check_test.go', ' || len(params.List[0].Names) > 1', '')],
 'V47-parameter-type-not-checked': [('adr_check_test.go', 'ok && local != "" && pkg.Name == local && sel.Sel.Name == typ', 'ok && local != "" && pkg.Name == local')],
 'V48-lowercase-after-prefix-runs': [('adr_check_test.go', 'return rest == "" || !unicode.IsLower(r)', 'return rest == "" || !unicode.IsLower(r) || true')],
 'V49-target-pattern-letters-only': [('adr_check_test.go', '`^make ([A-Za-z0-9_.-]+)$`', '`^make ([a-z-]+)$`')],
 'V50-phony-counts': [('adr_check_test.go', 'if t != ".PHONY" {', 'if true {')],
 'V51-prerequisites-count': [('adr_check_test.go', 'for _, t := range strings.Fields(m[1]) {', 'for _, t := range strings.Fields(m[1] + " " + m[3]) {')],
 'V52-recipes-count': [('adr_check_test.go', 'if wasContinued || strings.HasPrefix(line, "\\t") {', 'if wasContinued {')],
 'V53-define-counts': [('adr_check_test.go', '\t\tcase makeDefine.MatchString(trimmed):\n\t\t\tdefine++\n', '')],
 'V54-ifeq-counts': [('adr_check_test.go', '(ifeq|ifneq|ifdef|ifndef)', '(ifneq|ifdef|ifndef)')],
 'V55-ifneq-counts': [('adr_check_test.go', '(ifeq|ifneq|ifdef|ifndef)', '(ifeq|ifdef|ifndef)')],
 'V56-ifdef-counts': [('adr_check_test.go', '(ifeq|ifneq|ifdef|ifndef)', '(ifeq|ifneq|ifndef)')],
 'V57-ifndef-counts': [('adr_check_test.go', '(ifeq|ifneq|ifdef|ifndef)', '(ifeq|ifneq|ifdef)')],
 'V58-nested-conditionals-flat': [('adr_check_test.go', 'cond = max(cond-1, 0)', 'cond = 0')],
 'V59-assignment-is-a-rule': [('adr_check_test.go', 'strings.Contains(prereqs, "=")', 'strings.HasPrefix(prereqs, "=") || strings.HasPrefix(prereqs, ":=")')],
 'V60-colon-equals-is-a-rule': [('adr_check_test.go', 'strings.Contains(prereqs, "=")', 'strings.HasPrefix(prereqs, "=")')],
 'V61-continuation-lines-read': [('adr_check_test.go', 'if wasContinued || strings.HasPrefix', 'if wasContinued && false || strings.HasPrefix')],
 'V62-double-colon-is-no-rule': [('adr_check_test.go', '(::?)(.*)$`', '(:)([^:].*|)$`')],
 'V63-crlf-not-normalized-in-makefile': [('adr_check_test.go', 'strings.Split(strings.ReplaceAll(string(b), "\\r\\n", "\\n"), "\\n") {\n\t\twasContinued', 'strings.Split(string(b), "\\n") {\n\t\twasContinued')],
    'V64-target-variable-is-a-rule': [('adr_check_test.go', 'strings.Contains(prereqs, "=")', 'strings.Contains(prereqs, "=") && false')],
    'V65-target-variable-needs-spaces': [('adr_check_test.go', 'strings.Contains(prereqs, "=")', 'strings.Contains(prereqs, " = ")')],
    'V66-recipe-after-semicolon-read': [('adr_check_test.go', 'strings.Cut(m[3], ";")', 'strings.Cut(m[3], "\\x00")')],
    'V67-nested-modules-walked': [('adr_check_test.go', 'p != root && err == nil', 'err == nil && false')],
    'V68-root-go-mod-skips-the-root': [('adr_check_test.go', 'p != root && err == nil', 'err == nil')],
    'V77-import-alias-not-resolved': [('adr_check_test.go', 'return im.Name.Name, true', 'return "testing", true')],
    'V78-dot-import-accepted': [('adr_check_test.go', 'if im.Name.Name == "." || im.Name.Name == "_" {', 'if false {')],
    'V79-results-not-checked': [('adr_check_test.go', 'if fn.Type.Results != nil && len(fn.Type.Results.List) > 0 {', 'if false {')],
    'V89-make-comment-not-stripped': [('adr_check_test.go', 'strings.TrimSpace(stripMakeComment(line))', 'strings.TrimSpace(line)')],
    'V90-make-escaped-hash-is-a-rule': [('adr_check_test.go', 'escapedHash := strings.Contains(line, `\\#`)', 'escapedHash := false')],
    'V92-dash-target-is-a-make-target': [('adr_check_test.go', 'if strings.HasPrefix(t, "-") {', 'if false {')],
    'V91-import-path-not-unquoted': [('adr_check_test.go', 'err != nil || path != "testing" {', 'err != nil || path != "testing" || im.Path.Value != "\\"testing\\"" {')],
    'DV1-range-copy-ignores-repeated-midnight': [('datevalue.go', '\ts := m.expand(loc)\n', '\ts := m.expand(loc)\n\tif m.precision == PrecisionDay {\n\t\tz := m.zone(loc)\n\t\ts.start = time.Date(v.Year, time.Month(v.Month), v.Day, 0, 0, 0, 0, z).UTC()\n\t\ts.end = time.Date(v.Year, time.Month(v.Month), v.Day+1, 0, 0, 0, 0, z).UTC()\n\t}\n')],
    'DV2-range-ignores-hasZone': [('datevalue.go', 'precision: v.Precision, hasZone: v.HasZone,', 'precision: v.Precision, hasZone: false,')],
    'DV3-no-local-day-as-empty-interval': [('datevalue.go', '\tcase s.noDay:\n\t\treturn DateRange{}, ErrNoLocalDay\n', '\tcase s.noDay:\n\t\treturn DateRange{Start: s.start, End: s.end, Precision: v.Precision}, nil\n')],
    'DV4-validation-accepts-month-13': [('datevalue.go', '{"month", v.Month, 1, 12,', '{"month", v.Month, 1, 13,')],
    'DV5-validation-accepts-offset-15': [('datevalue.go', 'v.OffsetMinutes > 14*60', 'v.OffsetMinutes > 15*60')],
    'DV6-minute-treated-as-hour': [('datevalue.go', '\ts := m.expand(loc)\n', '\tif m.precision == PrecisionMinute {\n\t\tm.precision = PrecisionHour\n\t}\n\ts := m.expand(loc)\n')],
    'DV7-ms-width-as-second-shared': [('date.go', '\treturn time.Millisecond\n}', '\treturn time.Second\n}')],
    'DV8-offset-sign-inverted': [('datevalue.go', 'hasZone: v.HasZone, offsetMinutes: v.OffsetMinutes,', 'hasZone: v.HasZone, offsetMinutes: -v.OffsetMinutes,')],
    'DV9-precision-returned-differs': [('datevalue.go', 'return DateRange{Start: s.start, End: s.end, Precision: v.Precision}, nil', 'return DateRange{Start: s.start, End: s.end, Precision: PrecisionNone}, nil')],
    'DV10-open-start-true': [('datevalue.go', 'return DateRange{Start: s.start, End: s.end, Precision: v.Precision}, nil', 'return DateRange{Start: s.start, End: s.end, OpenStart: true, Precision: v.Precision}, nil')],
    'DV11-open-end-true': [('datevalue.go', 'return DateRange{Start: s.start, End: s.end, Precision: v.Precision}, nil', 'return DateRange{Start: s.start, End: s.end, OpenEnd: true, Precision: v.Precision}, nil')],
    'DV12-invalid-calendar-normalized': [('datevalue.go', '!= v.Day {\n\t\treturn bad(', '!= v.Day && false {\n\t\treturn bad(')],
    'DV13-no-local-time-and-day-swapped': [('datevalue.go', '\tcase s.noTime:\n\t\treturn DateRange{}, ErrNoLocalTime\n\tcase s.noDay:\n\t\treturn DateRange{}, ErrNoLocalDay\n', '\tcase s.noTime:\n\t\treturn DateRange{}, ErrNoLocalDay\n\tcase s.noDay:\n\t\treturn DateRange{}, ErrNoLocalTime\n')],
    'DV14-zone-data-as-invalid-value': [('datevalue.go', 'return DateRange{}, ErrZoneData', 'return DateRange{}, ErrInvalidDateValue')],
    'DV15-hour-in-missing-day-as-no-local-day': [('datevalue.go', '\tcase s.noTime:\n\t\treturn DateRange{}, ErrNoLocalTime\n', '\tcase s.noTime:\n\t\treturn DateRange{}, ErrNoLocalDay\n')],
    'DV17-negative-minute-accepted': [('datevalue.go', '{"minute", v.Minute, 0, 59, PrecisionMinute}', '{"minute", v.Minute, -1, 59, PrecisionMinute}')],
    'DV18-negative-second-accepted': [('datevalue.go', '{"second", v.Second, 0, 60, PrecisionSecond}', '{"second", v.Second, -1, 60, PrecisionSecond}')],
    'DV19-negative-finer-field-accepted': [('datevalue.go', 'case v.Precision < f.p && f.val != 0:', 'case v.Precision < f.p && f.val > 0:')],
    'DV20-precision-beyond-millisecond-accepted': [('datevalue.go', 'if v.Precision < PrecisionYear || v.Precision > PrecisionMillisecond {', 'if v.Precision < PrecisionYear {')],
    'DV21-negative-offset-without-zone-accepted': [('datevalue.go', '} else if v.OffsetMinutes != 0 {', '} else if v.OffsetMinutes > 0 {')],
    'DV16-validation-applied-in-extract': [('adr001.go', '\tif !x.validForm(v.Type(), m) {\n\t\twarn(reasonInvalidForm)', '\tif (DateValue{Year: m.year, Month: m.month, Day: m.day, Hour: m.hour, Minute: m.minute, Second: m.second, Millisecond: m.ms, Precision: m.precision, HasZone: m.hasZone, OffsetMinutes: m.offsetMinutes}).validate() != nil {\n\t\twarn(reasonUnparseable)\n\t\treturn DateRange{}, false\n\t}\n\tif !x.validForm(v.Type(), m) {\n\t\twarn(reasonInvalidForm)')],
}

ORACLES = "TestStringAddressDateShapedElements|TestDatePrecisionIntervals|TestDateTimeWithTime|TestInstant|TestDateFormsInvalidForTheirType|TestUnparseableDates|TestDatesInTheCallZone|TestPeriod|TestLoadPackagesVersionSynthetic|TestLoadPackagesDuplicateURL|TestLoadPackagesOrderIndependent|TestLoadPackagesIdenticalKeepsCore|TestCompareSemver|TestStringLiteralsGuard|TestLoadPackagesRealSets|TestFHIRNamesOnlyInADR001|TestTiming|TestDateOnStringIsUnsupported|TestDateOnAgeIsUnsupported|TestDateMetamorphicEquivalentForms|TestDateMetamorphicZoneShift|TestDateParamTypesCovered|TestNoDateValueDropped|TestDateFormsMatchRegex|TestOracleDate|TestOracleExpectedDate|TestOracleDateReasons|TestNumber|TestQuantity|TestCanonical|TestNonAffineSpecialUnitsHaveNoCanonical|TestBindingSystem|TestBounds|TestCanonicalOfDefinitionsFollowsEssence|TestCanonicalizerIsConcurrent|TestComposite|TestNear|TestSpecialNotImplemented|TestFilterOnce|TestCompositionRelation|TestUnionEquality|TestCompositeOracleSeesSharedNavigation|TestLocationsUnder|TestSearchParameterByCanonical|TestAllSearchParameters|TestUnknownParamTypesAreReported|TestEmbeddedMatchesPackages|TestDateFormSubstitution|TestHL7DateForms|TestLocalDayBounds|TestLocalDaysCoverTheirDate|TestLocalDayBoundsMatchBruteForce|TestZoneBoundsDefect|TestZoneBoundsDefectEdges|TestLocalDaysBounds|TestNextCalendarDay|TestZoneDataDefectIsReported|TestFhirpathInvalidFormsKnownLoss|TestSilentDateDropsSeesIdenticalValues|TestElementTypes|TestSubtypesAndValuelessRows|TestTokenIdentifier|TestProfiledTypesFollowTheirProfile|TestProfileForVersioned|TestDeriveAttachmentWithoutData|TestTypeSDVersionedProfile|TestNoProfileOnSpecialBuilders|TestAttachmentDigest|TestAttachmentSizeAndHashFromData|TestNoProfileOrAttachmentErrors|TestContainedOnlyWhereDefined|TestExcludeOfAPartialValueSet|TestBindingVersionFallbackIsRecorded|TestUnsourcedRecoversEveryCodedChoice|TestExcludeOfAnotherVersionIsNoCycle|TestFallbackOfANonWinningVersionIsRecorded|TestTypeOf|TestTypeOfMatchesGeneratedLeaves|TestCachePathFollowsAMovedCheckout|TestReadVerdictsAcceptsExplainedNoVerdict|TestPolicyHashSeesExceptionFlag|TestRepeatedCodeHasNoDisplay|TestForbiddenRulesJudgeLocations|TestMandatoryChildrenWritten|TestContainedHaveTheirMandatoryElements|TestListsDoNotRepeatCodes|TestNoObjectOnlyWithID|TestNarrativeHasDiv|TestContactPointEdgeUseFromBinding|TestResourceIDHasTheIDGrammar|TestCanonicalsUseThePlaceholderBase|TestCodingVersionOnlyOnFillers|TestUnsourcedOnlyOptionalRequired|TestUnsourcedElementsOnlyInTheirVariant|TestUnsourcedVariantAddsSomething|TestUnresolvedBindingsGolden|TestWholeSystemOfUnloadedCodeSystem|TestLanguageAndMimeTypeFromEnumeratedCodes|TestNotWholeSystem|TestOracleAmbiguousValue|TestDisplayFromConcept|TestDisplayNodesMatchTheirConcept|TestLoadPrecedence|TestTerminologyDefinesNoTypes|TestVersionedIncludeFallsBack|TestExpansionWithinOfficialExpansion|TestExcludeIsApplied|TestIncludeIntersectsItsValueSets|TestIncludeOfValueSetsOnlyIntersects|TestGenPackagesArePinned|TestGeneratedResources|TestNodesResolve|TestTextValuesUnique|TestBindingNodes|TestInstancesHaveAllVariants|TestListsVariantHasSecondCoding|TestEdgesHaveEveryForm|TestJudgeFixture|TestLoadDivergencesRejects|TestForVersion|TestIdentity|TestParseCoreManifest|TestCoreOfOfficialPackages|TestReadIsStrict|TestReadKeepsRawLocation|TestVerdictsRoundTrip|TestReadVerdictsRejects|TestParsePinnedPackages|TestEnvHash|TestBuildHome|TestCheckSummary|TestStale|TestLines|TestParseLog|TestHL7Verdicts|TestPolicyHash|TestCache|TestRunner|TestSourceCompleteness|TestSourceValues|TestSpec|TestReview|TestCore|TestUSCore|TestSelect|TestCARINBB|TestMCODE|TestR5Guide|TestPublishedCapabilityStatement|TestConflicts|TestResolution|TestLoserOnly|TestSingleCandidate|TestAbsentExperimental|TestExperimental|TestEmbeddedDataHasExperimental|TestDuplicateURLDiffering|TestUnsupported|TestNewReports|TestNewWithout|TestFilterOnly|TestEqualComparesAbstract|TestADRsHaveVerification|TestADRVerificationSection|TestADRVerificationCitations|TestADRVerificationInventory|TestADRVerificationTargets|TestDateValue|FuzzDateValueRange"


# Los oráculos de la comprobación de los ADR (plan 007), para sus mutaciones.
ADR_ORACLES = ["TestADRsHaveVerification", "TestADRVerificationSection", "TestADRVerificationCitations", "TestADRVerificationInventory", "TestADRVerificationTargets"]

# Los oráculos de concurrencia: solo un detector de carreras (-race) los hace
# fallar, así que corren aparte, con -race y sin packages (plan 005, §3.3).
RACE_ORACLES = "TestExtractIsConcurrent"

MODULE = "github.com/gofhir/searchindex"
CACHE = os.path.join(R, ".cache", "mutations.json")
# Cambiar al cambiar cómo se juzga una mutación (run): invalida la caché.
CACHE_VERSION = 2


def test_dependents(tags, deps_of=None):
    """Por paquete del módulo, los paquetes cuyos tests lo importan (directa o
    transitivamente, incluidos los de test) y él mismo. Una mutación en un
    paquete solo puede cambiar el resultado de esos tests: correr los demás
    cuesta sin detectar nada (medido: 30 a 40 s de compilación por mutación).
    Si se pasa deps_of, también anota los paquetes del módulo que compila el
    test de cada paquete."""
    pkgs = subprocess.run(["go", "list", *tags, "./..."], cwd=R, capture_output=True, text=True, check=True).stdout.split()
    dependents = {}
    for p in pkgs:
        deps = subprocess.run(["go", "list", *tags, "-test", "-deps", p], cwd=R, capture_output=True, text=True, check=True).stdout.split()
        for d in deps:
            if d.startswith(MODULE) and " " not in d:
                dependents.setdefault(d.split(" [")[0], set()).add(p)
                if deps_of is not None:
                    deps_of.setdefault(p, set()).add(d.split(" [")[0])
    return dependents


def sha(*parts):
    h = hashlib.sha256()
    for part in parts:
        h.update(part if isinstance(part, bytes) else part.encode())
        h.update(b"\0")
    return h.hexdigest()


def tree_hash(path):
    """Hash del contenido de un archivo o de todo un directorio, sin los
    archivos y carpetas ocultos (p. ej. .DS_Store)."""
    if os.path.isfile(path):
        return sha(open(path, "rb").read())
    items = []
    for root, dirs, files in os.walk(path):
        dirs[:] = sorted(d for d in dirs if not d.startswith("."))
        for f in sorted(f for f in files if not f.startswith(".")):
            full = os.path.join(root, f)
            items.append(os.path.relpath(full, path) + ":" + sha(open(full, "rb").read()))
    return sha(*items)


def package_hashes():
    """Por paquete del módulo, el hash de los archivos de su directorio (no
    los subdirectorios), de los que embebe y de su testdata: lo que compila o
    lee su test (R9-3: el testdata de un paquete, p. ej. internal/hl7/testdata,
    cambiaba el veredicto sin cambiar la clave)."""
    out = {}
    listing = subprocess.run(["go", "list", "-tags", "hl7", "-json", "./..."], cwd=R, capture_output=True, text=True, check=True).stdout
    for pkg in json.loads("[" + listing.replace("}\n{", "},\n{") + "]"):
        d = pkg["Dir"]
        # Sin los ocultos, que Go no compila ni embebe: un .DS_Store que
        # reescribe Finder invalidaba toda la caché (31-10-2026).
        files = sorted(f for f in os.listdir(d) if not f.startswith(".") and os.path.isfile(os.path.join(d, f)))
        files += sorted(pkg.get("EmbedFiles", []) + pkg.get("TestEmbedFiles", []))
        parts = [f + ":" + tree_hash(os.path.join(d, f)) for f in files]
        if os.path.isdir(os.path.join(d, "testdata")):
            parts.append("testdata:" + tree_hash(os.path.join(d, "testdata")))
        out[pkg["ImportPath"]] = sha(*parts)
    return out


def mutation_key(pairs, run_pkgs, deps_of, pkg_hash, common):
    """Todo lo que puede cambiar el veredicto de una mutación: ella misma, los
    oráculos, el ambiente (common) y los paquetes del módulo que compilan los
    tests que corre."""
    mods = sorted({d for p in run_pkgs for d in deps_of.get(p, {p})})
    return sha(json.dumps(pairs), ORACLES, RACE_ORACLES, common, *(m + ":" + pkg_hash.get(m, "") for m in mods))


def load_cache():
    try:
        data = json.load(open(CACHE))
    except (OSError, ValueError):
        return {}
    return data.get("entries", {}) if data.get("version") == CACHE_VERSION else {}


def save_cache(entries):
    """Escribe la caché de forma atómica. Se llama después de cada mutación
    juzgada: una corrida cortada (p. ej. por falta de memoria) retoma desde
    ahí en vez de repetir todo."""
    os.makedirs(os.path.dirname(CACHE), exist_ok=True)
    with open(CACHE + ".tmp", "w") as f:
        json.dump({"version": CACHE_VERSION, "entries": entries}, f, indent=0, sort_keys=True)
    os.replace(CACHE + ".tmp", CACHE)


def packages_for(pairs, dependents, candidates):
    """Los paquetes de candidates que pueden ver la mutación; todos si muta
    un archivo que no es Go."""
    out = set()
    for f, _, _ in pairs:
        if not f.endswith(".go"):
            return list(candidates)
        d = os.path.dirname(f)
        pkg = MODULE + ("/" + d if d else "")
        out |= dependents.get(pkg, {pkg})
    return ["./" + p[len(MODULE) + 1:] if p != MODULE else "." for p in candidates if p in out] or ["."]


def load_hints():
    """Por mutación, los oráculos que la detectaron la última vez: de la caché,
    sea cual sea su versión o su clave, y si no, del reporte más reciente.
    Solo ordenan la búsqueda; nunca deciden una detección."""
    hints = {}
    for path in sorted(glob.glob(os.path.join(R, "docs", "evidence", "*-mutations.md"))):
        for line in open(path):
            cells = [c.strip() for c in line.strip().strip("|").split("|")]
            if len(cells) >= 3:
                hints[cells[0]] = cells[2]
    try:
        for name, e in json.load(open(CACHE)).get("entries", {}).items():
            hints[name] = e.get("oracles", "")
    except (OSError, ValueError, AttributeError):
        pass
    out = {}
    for name, text in hints.items():
        tests = [t.strip() for t in text.split(",") if re.fullmatch(r"Test\w+", t.strip())]
        if tests:
            out[name] = tests
    return out


def failed(out):
    return [l.split()[2] for l in out.splitlines() if l.startswith("--- FAIL")]


def main():
    only = sys.argv[1:]
    # Antes de la línea base, que tarda: un id mal escrito falla al tiro
    # (ronda final del code review del 001c-2, Fable 1).
    unknown = [o for o in only if not any(n.split("-")[0] == o for n in muts)]
    if unknown:
        sys.exit("unknown mutation ids (use the prefix, e.g. Q6): " + ", ".join(unknown))
    tmp = tempfile.mkdtemp()
    # Una caché de compilación propia, que se borra al terminar: cada mutación
    # compila paquetes nuevos y la caché del usuario crecía unos 17 MB por
    # mutación (medido en el 001d).
    env = dict(os.environ, SEARCHINDEX_PACKAGES=os.path.join(R, ".cache/packages"), GOCACHE=os.path.join(tmp, "gocache"))
    rows, undetected, infra_errors = [], [], []
    # Línea base: sin mutar, los oráculos corren y pasan; si no, todo FAIL
    # contaría como detección (ronda 2 del review del 001b-2).
    base = subprocess.run(["go", "test", "-tags", "hl7", "-count=1", "-v", "-run", ORACLES, ".", "./datebounds", "./definitions", "./internal/gen", "./internal/hl7", "./ucum"], cwd=R,
                          capture_output=True, text=True, env=dict(env, SEARCHINDEX_SKIP_GOLDEN="1"))
    lines = base.stdout.splitlines()
    if base.returncode != 0 or not any(l.startswith("--- PASS") for l in lines) or any(l.startswith("--- SKIP") for l in lines):
        sys.exit("baseline: the oracles do not run and pass without mutations:\n" + base.stdout[-2000:] + base.stderr[-2000:])
    race = subprocess.run(["go", "test", "-race", "-count=1", "-v", "-run", "^(" + RACE_ORACLES + ")$", "."], cwd=R, capture_output=True, text=True,
                          env={k: v for k, v in env.items() if k != "SEARCHINDEX_PACKAGES"})
    if race.returncode != 0 or "--- PASS" not in race.stdout:
        sys.exit("baseline: the race oracles do not pass without mutations:\n" + race.stdout[-2000:] + race.stderr[-2000:])
    deps_of = {}
    unit_deps, oracle_deps = test_dependents([], deps_of), test_dependents(["-tags", "hl7"], deps_of)
    oracle_pkgs = [MODULE, MODULE + "/datebounds", MODULE + "/definitions", MODULE + "/internal/gen", MODULE + "/internal/hl7", MODULE + "/ucum"]
    unit_pkgs = sorted({p for ps in unit_deps.values() for p in ps})
    pkg_hash = package_hashes()
    goversion = subprocess.run(["go", "version"], capture_output=True, text=True, check=True).stdout
    # Lo que leen los tests además del código: los packages fijados y los datos.
    common = sha(str(CACHE_VERSION), goversion, *(tree_hash(os.path.join(R, f)) for f in ["go.mod", "go.sum", "scripts/packages.sha256", "scripts/hl7-packages.sha256", "scripts/validator.sha256", "testdata"]))
    fresh = os.environ.get("MUTATION_FRESH") == "1"
    cache = {} if fresh else load_cache()
    hints = load_hints()

    def key_of(pairs):
        run_pkgs = {MODULE + ("/" + p[2:] if p != "." else "") for p in packages_for(pairs, unit_deps, unit_pkgs) + packages_for(pairs, oracle_deps, oracle_pkgs)}
        return mutation_key(pairs, run_pkgs, deps_of, pkg_hash, common)

    def oracle_run(pattern, pairs, repo):
        """Corre los oráculos que calzan con pattern; -failfast: basta una falla
        para la detección. Devuelve los oráculos que fallaron, [] si ninguno
        corrió (un skip no corre)."""
        out = subprocess.run(["go", "test", "-tags", "hl7", "-count=1", "-failfast", "-v", "-run", pattern, *packages_for(pairs, oracle_deps, oracle_pkgs)], cwd=repo,
                             capture_output=True, text=True, env=dict(env, SEARCHINDEX_SKIP_GOLDEN="1")).stdout
        ran = any(l.startswith(("--- PASS", "--- FAIL")) for l in out.splitlines())
        return [] if not ran else [l.split()[2] for l in out.splitlines() if l.startswith("--- FAIL") and "/" not in l.split()[2]]

    def race_run(repo):
        """Corre los oráculos de concurrencia con -race, sin packages (como
        make check). Devuelve (los que fallaron, error de infraestructura)."""
        unit_env = {k: v for k, v in env.items() if k != "SEARCHINDEX_PACKAGES"}
        proc = subprocess.run(["go", "test", "-race", "-count=1", "-failfast", "-v", "-run", "^(" + RACE_ORACLES + ")$", "."], cwd=repo,
                              capture_output=True, text=True, env=unit_env)
        lines = proc.stdout.splitlines()
        failed_tests = [l.split()[2] for l in lines if l.startswith("--- FAIL") and "/" not in l.split()[2]]
        if proc.returncode == 0 or failed_tests:
            return failed_tests, ""
        # Una salida distinta de cero sin --- FAIL solo es una detección con
        # evidencia de concurrencia: el detector de carreras o un fatal del
        # runtime sobre un map (lecturas y escrituras). Cualquier otra cosa
        # (un hilo que no se crea, un timeout, un pánico ajeno) es un fallo de
        # infraestructura, no una detección (ronda 1 del review del 005, R1-4).
        out = proc.stdout + proc.stderr
        if "WARNING: DATA RACE" in out or "fatal error: concurrent map" in out:
            return [RACE_ORACLES], ""
        why = " ".join(out.strip().splitlines()[-2:])[:200].replace("|", "/")
        return [], f"exit {proc.returncode}: {why}"

    def run(name, pairs, repo):
        """Aplica una mutación en una copia del repo y la juzga: (fila, detectada)."""
        shutil.rmtree(repo, ignore_errors=True)
        shutil.copytree(R, repo, ignore=shutil.ignore_patterns(".cache", ".git"))
        os.symlink(os.path.join(R, ".cache"), os.path.join(repo, ".cache"))
        for f, old, new in pairs:
            p = os.path.join(repo, f)
            text = open(p).read()
            if old not in text:
                return (name, "-", "**NOT APPLIED** (the code changed; update the mutation)", ""), False
            open(p, "w").write(text.replace(old, new, 1))
        # Con el tag hl7: si no, una mutación en un archivo de ese tag que no
        # compila pasa por «sin detectar» en vez de «no compila».
        vet = subprocess.run(["go", "vet", "-tags", "hl7", "./..."], cwd=repo, capture_output=True, text=True, env=env)
        if vet.returncode != 0:
            why = " ".join((vet.stderr or vet.stdout).strip().splitlines()[:2])[:200].replace("|", "/")
            return (name, "-", f"**DOES NOT COMPILE** (fix the mutation): {why}", ""), False
        unit_env = {k: v for k, v in env.items() if k != "SEARCHINDEX_PACKAGES"}
        unit = failed(subprocess.run(["go", "test", "-count=1", *packages_for(pairs, unit_deps, unit_pkgs)], cwd=repo, capture_output=True, text=True, env=unit_env).stdout)
        # El repo sin mutar pasa todos los oráculos, así que cualquier --- FAIL
        # de un oráculo que corrió es una detección. Primero, solo los que la
        # detectaron la última vez (y siguen en ORACLES); si ninguno falla, todos.
        # Así «sin detectar» sigue exigiendo que pasen todos los oráculos.
        first = [t for t in hints.get(name, []) if re.search(ORACLES, t)]
        # Las mutaciones de la comprobación de los ADR (plan 007) solo las ven
        # sus propios oráculos: se prueban primero, sin esperar a las pistas.
        if not first and all(f == "adr_check_test.go" for f, _, _ in pairs):
            first = ADR_ORACLES
        oracles = []
        infra = ""
        if re.search(RACE_ORACLES, " ".join(hints.get(name, []))):
            oracles, infra = race_run(repo)
        if not oracles and first:
            oracles = oracle_run("^(" + "|".join(first) + ")$", pairs, repo)
        if not oracles:
            oracles = oracle_run(ORACLES, pairs, repo)
        if not oracles and not infra:
            oracles, infra = race_run(repo)
        if infra and not oracles:
            print(f"{name}: infrastructure error: {infra}", flush=True)
            return (name, str(len(unit)), f"**INFRASTRUCTURE ERROR** (not a detection; rerun): {infra}", ""), False
        print(f"{name}: unit tests failing {len(unit)}; oracles failing {oracles}", flush=True)
        return (name, str(len(unit)), ", ".join(oracles) or "**none**", ""), bool(oracles)

    # Cada worker usa siempre la misma ruta de copia, para que la caché de
    # compilación de Go sirva entre mutaciones (medido: una ruta nueva
    # recompila todo, unos 40 s).
    workers = int(os.environ.get("MUTATION_WORKERS", "3"))
    free = queue.Queue()
    for w in range(workers):
        free.put(os.path.join(tmp, f"repo{w}"))

    def job(item):
        name, pairs = item
        key = key_of(pairs)
        hit = cache.get(name)
        # Solo se reutiliza una detección: lo no detectado se juzga siempre.
        if hit and hit["key"] == key:
            print(f"{name}: reused from {hit['stamp']}", flush=True)
            return (name, hit["unit"], hit["oracles"], "reused " + hit["stamp"]), True, key
        repo = free.get()
        try:
            row, detected = run(name, pairs, repo)
            return row, detected, key
        finally:
            free.put(repo)

    stamp = datetime.datetime.now().strftime("%Y-%m-%d-%H%M")
    todo = [(n, ps) for n, ps in muts.items() if not only or n.split("-")[0] in only]
    entries = load_cache()
    reused = 0
    with concurrent.futures.ThreadPoolExecutor(max_workers=workers) as pool:
        for row, detected, key in pool.map(job, todo):
            rows.append(row)
            if not detected:
                (infra_errors if "INFRASTRUCTURE ERROR" in row[2] else undetected).append(row[0])
                entries.pop(row[0], None)
            elif row[3]:
                reused += 1
            else:
                entries[row[0]] = {"key": key, "unit": row[1], "oracles": row[2], "stamp": stamp}
            if not row[3]:
                save_cache(entries)
    shutil.rmtree(tmp, ignore_errors=True)
    # Al final, solo las mutaciones que existen.
    save_cache({n: e for n, e in entries.items() if n in muts})
    head = subprocess.run(["git", "rev-parse", "--short", "HEAD"], cwd=R, capture_output=True, text=True).stdout.strip()
    dirty = subprocess.run(["git", "status", "--porcelain"], cwd=R, capture_output=True, text=True).stdout.strip()
    os.makedirs(os.path.join(R, "docs", "evidence"), exist_ok=True)
    path = os.path.join(R, "docs", "evidence", stamp + "-mutations.md")
    with open(path, "w") as f:
        f.write(f"# Mutations {stamp}\n\nGenerated by `make mutations` at commit `{head}`" + (" (with uncommitted changes)" if dirty else "") + ".\n\n")
        f.write("Oracles are run without the golden files (SEARCHINDEX_SKIP_GOLDEN=1): the oracles first run without mutations and must pass (the baseline); then a mutation counts as detected only if an oracle ran and failed (not a skip). The unit column runs without packages, so it excludes the tests that need them. Each mutation first runs, with -failfast, the oracles that detected it last time; only if none fails are all oracles run, so the oracles column lists the first failures, not every oracle that detects it.\n\n")
        f.write(f"Run: {len(rows) - reused} judged now, {reused} reused from an earlier run with the same key (the mutation, the oracles, the environment and the module packages its tests compile)" + (" — fresh run, cache ignored" if fresh else "") + ".\n\n")
        f.write("| Mutation | Unit tests failing | Oracles failing (no golden) | Run |\n| --- | --- | --- | --- |\n")
        for name, unit, oracles, how in rows:
            f.write(f"| {name} | {unit} | {oracles} | {how or 'now'} |\n")
        f.write("\n")
        if infra_errors:
            f.write(f"**Infrastructure errors** (not a detection; rerun): {', '.join(infra_errors)}\n\n")
        if undetected:
            f.write(f"**Undetected:** {', '.join(undetected)}\n")
        elif not infra_errors:
            f.write("All mutations detected by an oracle.\n")
    print(path)
    sys.exit(1 if undetected or infra_errors else 0)


if __name__ == "__main__":
    main()
