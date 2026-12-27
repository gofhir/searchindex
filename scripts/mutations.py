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
F = 'definitions/fromcontext.go'
DATA = 'definitions/data.go'
DD = 'definitions/definitions.go'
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
 "N4-canonical-keeps-version": [("adr001.go", 'u, v, hasVersion := strings.Cut(s, "|")', 'u, v, hasVersion := s, "", false')],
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
 "X7-logical-loses-type": [("adr001.go", 'r.Kind != KindContained && r.Kind != KindUnknown && r.Kind != KindDisplay {', 'r.Kind != KindContained && r.Kind != KindUnknown && r.Kind != KindDisplay && r.Kind != KindLogical {')],
 "X8-urn-ignores-type": [("adr001.go", 'r.Kind != KindContained && r.Kind != KindUnknown && r.Kind != KindDisplay {', 'r.Kind != KindContained && r.Kind != KindUnknown && r.Kind != KindDisplay && r.Kind != KindURN {')],
 "X9-gen-no-edges-variant": [("internal/gen/build.go", '\tout = append(out, lists, forms, edges)\n', '\t_ = edges\n\tout = append(out, lists, forms)\n')],
 "X10-gen-declared-equals-code": [("internal/gen/build.go", '	declared := t.declared\n', '	declared := t.Code\n')],
 "X11-coding-system-only-dropped": [("adr001.go", 'if !hasSystem && !hasCode && display == "" {', '_ = hasSystem\n\tif !hasCode && display == "" {')],
 "X12-literal-drops-identifier": [("adr001.go", '	r.IdentifierSystem, r.IdentifierValue = system, value\n\tadd(r)', '	if !hasLiteral {\n\t\tr.IdentifierSystem, r.IdentifierValue = system, value\n\t}\n\tadd(r)')],
 "X13-canonical-version-kept": [("adr001.go", 'return Reference{Kind: KindCanonical, URL: url, Version: version, Fragment: fragment}', '_ = url\n\treturn Reference{Kind: KindCanonical, URL: s, Version: version, Fragment: fragment}')],
 "X14-contactpoint-kind-code": [("adr001.go", '				add(Token{Code: value, Kind: t})\n\t\t\t\treturn produced\n\t\t\t}\n\t\t\treturn empty', '				add(Token{Code: value, Kind: "code"})\n\t\t\t\treturn produced\n\t\t\t}\n\t\t\treturn empty')],
 "X15-gen-no-contactpoint-edge": [("internal/gen/build.go", 'case b.v.edges && code == typeContactPoint:', 'case false && code == typeContactPoint:')],
 "X16-gen-no-reference-edge": [("internal/gen/build.go", '	if b.v.edges {\n\t\tdefer func() { b.edge, b.edgeAt = "", "" }()\n\t\tb.edgeAt = loc\n\t\tb.refIndex++', '	if false {\n\t\tdefer func() { b.edge, b.edgeAt = "", "" }()\n\t\tb.edgeAt = loc\n\t\tb.refIndex++')],
 "X17-display-only-coding-dropped": [("adr001.go", 'if !hasSystem && !hasCode && display == "" {', 'if !hasSystem && !hasCode {')],
 "X18-identifier-type-text-from-coding-display": [("adr001.go", 'tok.Text, _ = typ.ReadString("text")', 'tok.Text, _ = typ.ReadString("text")\n\t\t\t\tif tok.Text == "" {\n\t\t\t\t\ttok.Text = "x"\n\t\t\t\t}')],
 "X19-extra-warning-on-empty-identifier": [("adr001.go", '			if !hasSystem && !hasValue && tok.Text == "" && tok.AssignerDisplay == "" {\n\t\t\t\treturn empty', '			if !hasSystem && !hasValue && tok.Text == "" && tok.AssignerDisplay == "" {\n\t\t\t\tadd(Token{Kind: t})\n\t\t\t\treturn empty')],
 "Y1-gen-concept-notext-keeps-text": [("internal/gen/build.go", 'b.edge, withText = EdgeConceptNoText, false', 'b.edge = EdgeConceptNoText')],
 "Y2-gen-identifier-edge2-gets-typetext": [("internal/gen/build.go", '		return map[string]any{keySystem: sys, keyValue: val, keyType: map[string]any{keyCoding: []any{map[string]any{keyVersion: version}}}}, true', '		tt := "gen " + pathHash(loc) + " edge2"\n\t\tb.leaf(loc+"."+keyType+"."+keyText, typeString, tt, false)\n\t\treturn map[string]any{keySystem: sys, keyValue: val, keyType: map[string]any{keyText: tt, keyCoding: []any{map[string]any{keyVersion: version}}}}, true')],
 "Y3-gen-urn-edge-without-type": [("internal/gen/build.go", '		r[keyType] = target\n\t\tb.leaf(loc+"."+keyType, typeURI, target, true)\n\t\tb.leaf(loc+"."+keyReference, typeString, ref, false)', '		if b.edge == EdgeReferenceAll {\n\t\t\tr[keyType] = target\n\t\t\tb.leaf(loc+"."+keyType, typeURI, target, true)\n\t\t}\n\t\tb.leaf(loc+"."+keyReference, typeString, ref, false)')],
 "Y4-no-empty-warning-for-token": [("extractor.go", '		case empty:\n', '		case empty:\n\t\t\tif sp.Type == paramToken {\n\t\t\t\tbreak\n\t\t\t}\n')],
 "Y5-duplicate-empty-warning": [("extractor.go", '\t\t\twarn(reasonNoEntries(v.Type()), rawValue(v))\n', '\t\t\twarn(reasonNoEntries(v.Type()), rawValue(v))\n\t\t\tres.Warnings = append(res.Warnings, res.Warnings[len(res.Warnings)-1])\n')],
 "Y7-urn-gets-id": [("adr001.go", '	r.IdentifierSystem, r.IdentifierValue = system, value\n\tadd(r)', '	if r.Kind == KindURN {\n\t\tr.ID = "x"\n\t}\n\tr.IdentifierSystem, r.IdentifierValue = system, value\n\tadd(r)')],
 "Y10-concept-empty-silenced": [("adr001.go", '\tif result == empty && text != "" {', '\tif result == empty && text == "" && len(cc.GetCollection("coding")) > 0 {\n\t\tresult = produced\n\t}\n\tif result == empty && text != "" {')],
 "Y11-identifier-empty-silenced": [("adr001.go", '			if !hasSystem && !hasValue && tok.Text == "" && tok.AssignerDisplay == "" {\n\t\t\t\treturn empty', '			if !hasSystem && !hasValue && tok.Text == "" && tok.AssignerDisplay == "" {\n\t\t\t\treturn produced')],
 "Y12-contactpoint-empty-silenced": [("adr001.go", '				add(Token{Code: value, Kind: t})\n\t\t\t\treturn produced\n\t\t\t}\n\t\t\treturn empty', '				add(Token{Code: value, Kind: t})\n\t\t\t\treturn produced\n\t\t\t}\n\t\t\treturn produced')],
 "Y13-coding-version-only-silenced": [("adr001.go", '	if !hasSystem && !hasCode && display == "" {\n\t\treturn empty', '	if !hasSystem && !hasCode && display == "" {\n\t\tif text == "" && kind == typeCoding {\n\t\t\treturn produced\n\t\t}\n\t\treturn empty')],
 "Z1-Y1plusX6": [("internal/gen/build.go", 'b.edge, withText = EdgeConceptNoText, false', 'b.edge = EdgeConceptNoText'), ("adr001.go", 'if result == empty && text != "" {', 'if result == empty {')],
 "Z2-Y3plusX8": [("internal/gen/build.go", '		r[keyType] = target\n\t\tb.leaf(loc+"."+keyType, typeURI, target, true)\n\t\tb.leaf(loc+"."+keyReference, typeString, ref, false)', '		if b.edge == EdgeReferenceAll {\n\t\t\tr[keyType] = target\n\t\t\tb.leaf(loc+"."+keyType, typeURI, target, true)\n\t\t}\n\t\tb.leaf(loc+"."+keyReference, typeString, ref, false)'), ("adr001.go", 'r.Kind != KindContained && r.Kind != KindUnknown && r.Kind != KindDisplay {', 'r.Kind != KindContained && r.Kind != KindUnknown && r.Kind != KindDisplay && r.Kind != KindURN {')],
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
 "W1-urn-type-not-resource-plus-X8": [("internal/gen/build.go", '		r[keyType] = target\n\t\tb.leaf(loc+"."+keyType, typeURI, target, true)\n\t\tb.leaf(loc+"."+keyReference, typeString, ref, false)', '		if b.edge == EdgeReferenceURNType {\n\t\t\ttarget = "http://example.org/gen/" + pathHash(loc)\n\t\t}\n\t\tr[keyType] = target\n\t\tb.leaf(loc+"."+keyType, typeURI, target, b.edge != EdgeReferenceURNType)\n\t\tb.leaf(loc+"."+keyReference, typeString, ref, false)'), ("adr001.go", 'r.Kind != KindContained && r.Kind != KindUnknown && r.Kind != KindDisplay {', 'r.Kind != KindContained && r.Kind != KindUnknown && r.Kind != KindDisplay && r.Kind != KindURN {')],
 "W2-urn-type-not-resource": [("internal/gen/build.go", '		r[keyType] = target\n\t\tb.leaf(loc+"."+keyType, typeURI, target, true)\n\t\tb.leaf(loc+"."+keyReference, typeString, ref, false)', '		if b.edge == EdgeReferenceURNType {\n\t\t\ttarget = "http://example.org/gen/" + pathHash(loc)\n\t\t}\n\t\tr[keyType] = target\n\t\tb.leaf(loc+"."+keyType, typeURI, target, b.edge != EdgeReferenceURNType)\n\t\tb.leaf(loc+"."+keyReference, typeString, ref, false)')],
 "W3-singleton-path-adds-entry": [("extractor.go", '		res.warn(sp, reasonEvaluationPrefix+err.Error())\n\t\treturn nil, false', '		res.warn(sp, reasonEvaluationPrefix+err.Error())\n\t\tres.Index.addToken(sp.Code, Token{Code: "x"})\n\t\treturn nil, false')],
 "W4-edgeat-parent": [("internal/gen/build.go", '		defer func() { b.edge, b.edgeAt = "", "" }()\n\t\tb.edgeAt = loc\n\t\tb.edgeIndex++', '		defer func() { b.edge, b.edgeAt = "", "" }()\n\t\tb.edgeAt = loc[:strings.LastIndex(loc, ".")]\n\t\tb.edgeIndex++')],
 'F7-identifier-type-text-reverted': [('adr001.go', 'if !hasSystem && !hasValue && tok.Text == "" && tok.AssignerDisplay == "" {', 'if !hasSystem && !hasValue {')],
 'F9-urn-type-not-from-reference-type': [('source_rules_test.go', '\t\tif cand == r {', '\t\tif cand.URL == r.URL && cand.Kind == r.Kind && cand.ID == r.ID && cand.Version == r.Version && cand.IdentifierSystem == r.IdentifierSystem && cand.IdentifierValue == r.IdentifierValue {')],
 'F14-token-text-not-associated': [('source_rules_test.go', '\tif t.Display != str(o.obj, "display") || t.Text != tokenText(o) || t.AssignerDisplay != assignerDisplay(o.obj) {', '\tif t.Display != str(o.obj, "display") {')],
 'F16-reference-id-not-exact': [('source_rules_test.go', '\t\tif cand == r {', '\t\tif cand.URL == r.URL && cand.Kind == r.Kind && cand.Type == r.Type && strings.HasPrefix(cand.ID, r.ID) && cand.Version == r.Version && cand.IdentifierSystem == r.IdentifierSystem && cand.IdentifierValue == r.IdentifierValue {')],
 'F17-reference-kind-ignored': [('source_rules_test.go', '\t\tif cand == r {', '\t\tif cand.URL == r.URL && cand.Type == r.Type && cand.ID == r.ID && cand.Version == r.Version && cand.IdentifierSystem == r.IdentifierSystem && cand.IdentifierValue == r.IdentifierValue {')],
 'F18-keyless-token-any-object': [('source_rules_test.go', '\t\treturn (t.Display != "" || t.Text != "" || t.AssignerDisplay != "") && !hasIndexableCoding(o.obj)', '\t\treturn true')],
 'F19-reference-version-ignored': [('source_rules_test.go', '\t\tif cand == r {', '\t\tif cand.URL == r.URL && cand.Kind == r.Kind && cand.Type == r.Type && cand.ID == r.ID && cand.IdentifierSystem == r.IdentifierSystem && cand.IdentifierValue == r.IdentifierValue {')],
 'F20-logical-type-not-a-resource': [('source_rules_test.go', '\t\tif t := str(o.obj, "type"); isResource(t) {', '\t\tif t := str(o.obj, "type"); true {')],
 'F21-identifier-types-not-from-raw': [('source_rules_test.go', '\tif !sameTypes(o.obj, t.Types) {', '\tif false {')],
 'F22-primitive-any-code': [('source_rules_test.go', 'len(t.Types) == 0 && t.Code == *o.prim', 'len(t.Types) == 0')],
 'F23-text-only-beside-coded': [('source_rules_test.go', '\t\treturn (t.Display != "" || t.Text != "" || t.AssignerDisplay != "") && !hasIndexableCoding(o.obj)', '\t\treturn (t.Display != "" || t.Text != "" || t.AssignerDisplay != "")')],
 'F27-any-capitalized-type': [('source_rules_test.go', '\tliteral := m != nil && isResource(m[2])', '\tliteral := m != nil')],
 'F31-unknown-takes-reference-type': [('source_rules_test.go', '\tif r.Kind != searchindex.KindUnknown && r.Type == "" && rtype != "" && isResource(rtype) {', '\tif r.Type == "" && rtype != "" && isResource(rtype) {')],
 'F32-sources-at-any-depth': [('source_rules_test.go', 'func isSource(o rawNode) bool {\n', 'func isSource(o rawNode) bool {\n\tif true {\n\t\treturn true\n\t}\n')],
 'F33-canonical-version-dropped': [('source_rules_test.go', '{{Kind: searchindex.KindCanonical, URL: url, Version: version, Fragment: fragment}}', '{{Kind: searchindex.KindCanonical, URL: url, Version: version, Fragment: fragment}, {Kind: searchindex.KindCanonical, URL: url}}')],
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
 'K42-origin-reason-as-data': [('adr001.go', '\t\t} else {\n\t\t\tsink.warn(reasonSampledNoOrigin)', '\t\t} else {\n\t\t\tsink.warn(reasonSampledNoData)')],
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
 'C7-component-without-model': [('composite.go', 'opts := slices.Clip(evalOpts)', 'opts := []fhirpath.EvalOption{}')],
 'C8-resource-is-the-element': [('composite.go', '"slices"', '"slices"\n\t"strings"'), ('composite.go', 'x.cache.Get("%" + focusVariable + ".select(" + c.Expression + ")")', 'x.cache.Get("%" + focusVariable + ".select(" + strings.ReplaceAll(c.Expression, "%resource", "$this") + ")")')],
 'C9-date-without-call-zone': [('composite.go', '\t\t\t\tout, reason := x.value(ctype, v, loc, sink)', '\t\t\t\tout, reason := x.value(ctype, v, time.UTC, sink)')],
 'C10-quantity-without-canonical': [('composite.go', 'quantity:  func(q Quantity) { add(Value{Quantity: &q}) },', 'quantity:  func(q Quantity) { q.Canonical = nil; add(Value{Quantity: &q}) },')],
 'C11-root-sees-contained': [('composite.go', '\tcol, ok := x.evaluate(doc, sp, res, evalOpts, nil)\n\tif !ok {\n\t\treturn\n\t}', '\tcol, ok := x.evaluate(doc, sp, res, evalOpts, nil)\n\tif !ok {\n\t\treturn\n\t}\n\tif ce, err := x.cache.Get("%resource.contained"); err == nil {\n\t\tif more, err := doc.EvaluateWithOptions(ce, x.opts...); err == nil {\n\t\t\tcol = append(col, more...)\n\t\t}\n\t}')],
 'C12-canonical-version-ignored': [('definitions/definitions.go', 'if !ok || (versioned && version != sp.Version) {', 'if !ok || (versioned && version == "x") {')],
 'C13-near-through-float': [('adr001.go', '\treturn decimalOf(raw)\n}', '\td, ok := decimalOf(raw)\n\treturn decimal.NewFromFloat(d.InexactFloat64()), ok\n}')],
 'C14-component-error-keeps-entries': [('composite.go', 'reasonCompositePrefix, i+1, err), ""))\n\t\t\t\treturn', 'reasonCompositePrefix, i+1, err), ""))\n\t\t\t\tcontinue')],
 'C15-near-by-shape': [('adr001.go', 'if !ok || o.ElementPath() != elementPosition {', 'if !ok {')],
 'C16-unresolved-only-at-extract': [('composite.go', '\t\tif def.reason != "" {\n\t\t\tx.unsupport(sp, "", def.reason)\n\t\t}\n\t}\n}', '\t}\n}')],
 # Plan 004 §2.4: el oráculo de los generados.
 'C20-oracle-drops-first-element': [('generated_composite_test.go', '\tfor i := range elements {\n\t\ttuples[i] = make([][]string, len(sp.Components))', '\tfor i := range elements {\n\t\tif i == 0 {\n\t\t\tcontinue\n\t\t}\n\t\ttuples[i] = make([][]string, len(sp.Components))')],
 'C21-oracle-fixed-focus': [('generated_composite_test.go', 'eval(fmt.Sprintf("(%s)[%d].select(%s)", sp.Expression, i, c.Expression))', 'eval(fmt.Sprintf("(%s)[%d].select(%s)", sp.Expression, 0*i, c.Expression))')],
 'C22-oracle-mixes-siblings': [('generated_composite_test.go', 'eval(fmt.Sprintf("(%s)[%d].select(%s)", sp.Expression, i, c.Expression))', 'eval(fmt.Sprintf("(%s)[%d].select(%s)", sp.Expression, (i+ci)%len(elements), c.Expression))')],
 'C23-oracle-first-union-branch': [('generated_composite_test.go', '\telements, err := eval(sp.Expression)', '\telements, err := eval(strings.Split(sp.Expression, " | ")[0])')],
 # Plan 004 §2.1: cada clase del diferencial sin su prueba.
 'C42-one-component-on-next-element': [('composite.go', '\tfor _, el := range col {', '\tfor k, el := range col {'), ('composite.go', '\t\t\tvals, err := doc.EvaluateWithOptions(expr, elOpts...)', '\t\t\tuse := elOpts\n\t\t\tif i == 1 && k+1 < len(col) {\n\t\t\t\tuse = append(slices.Clip(opts), fhirpath.WithVariable(focusVariable, types.Collection{col[k+1]}))\n\t\t\t}\n\t\t\tvals, err := doc.EvaluateWithOptions(expr, use...)')],
 'C43-component-error-drops-warnings': [('composite.go', '\t\t\t\tres.Warnings = append(res.Warnings, warnings...)\n\t\t\t\tres.Warnings = append(res.Warnings, newWarning(', '\t\t\t\tres.Warnings = append(res.Warnings, newWarning(')],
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
 'C65-relation-and-composite-empty': [('extractor.go', '\texpr, err := x.cache.Get(sp.Expression)\n\tif err != nil {\n\t\tx.unsupport(sp, "", "expression does not compile: "+err.Error())\n\t\treturn nil, false\n\t}', '\texpr, err := x.cache.Get(sp.Expression)\n\tif err != nil {\n\t\tx.unsupport(sp, "", "expression does not compile: "+err.Error())\n\t\treturn nil, false\n\t}\n\tif sp.Type == paramComposite || strings.Contains(sp.Expression, "].select(") {\n\t\treturn nil, false\n\t}')],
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
 'S12-canonical-read-as-literal': [('adr001.go', '\t\t\tadd(canonicalReference(val.Value()))', '\t\t\tadd(x.parse(val.Value()))')],
 'S13-oracle-accepts-both-primitive-readings': [('source_rules_test.go', '\t\tif o.canonical {\n\t\t\turl, version, fragment := canonicalSource(text)\n\t\t\treturn []searchindex.Reference{{Kind: searchindex.KindCanonical, URL: url, Version: version, Fragment: fragment}}\n\t\t}\n\t\treturn []searchindex.Reference{readReferenceFor(text, "", isResource, o.r5)}', '\t\turl, version, fragment := canonicalSource(text)\n\t\treturn []searchindex.Reference{{Kind: searchindex.KindCanonical, URL: url, Version: version, Fragment: fragment}, readReferenceFor(text, "", isResource, o.r5)}')],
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
 'A4-resolver-counts-calls': [('extractor.go', 'type resolver struct {\n\tisResource func(string) bool\n\tqualified  bool\n}', 'type resolver struct {\n\tisResource func(string) bool\n\tqualified  bool\n\tcalls      int\n}'),
   ('extractor.go', '	ref := parseReference(reference, r.isResource, r.qualified)\n	if ref.Fragment != "" {', '	r.calls++\n	ref := parseReference(reference, r.isResource, r.qualified)\n	if ref.Fragment != "" {')],
 'A5-canonicalizer-counts-calls': [('ucum/ucum.go', 'type Canonicalizer struct {\n\tsvc ucum.ExactService\n}', 'type Canonicalizer struct {\n\tsvc   ucum.ExactService\n\tcalls int\n}'),
   ('ucum/ucum.go', '	if code == "" {\n		return ucum.RatPair{}, false\n	}\n	p, err := c.svc.CanonicalRat', '	c.calls++\n	if code == "" {\n		return ucum.RatPair{}, false\n	}\n	p, err := c.svc.CanonicalRat')],
 'J1-fhir-name-outside-adr001-root': [('reference.go', 'import "strings"', 'import "strings"\n\nvar _ = "Patient.birthDate"')],
 'J2-fhir-name-outside-adr001-ucum': [('ucum/ucum.go', '// Canonicalizer implementa', 'var _ = "Observation.value"\n\n// Canonicalizer implementa')],
 'J3-guard-skips-json-prefixed-literals': [('fhirnames_test.go', '\t\tif !allowed[l.lit] {\n\t\t\tout = append(out, l)', '\t\tif !allowed[l.lit] && !strings.HasPrefix(l.lit, "`json:") {\n\t\t\tout = append(out, l)')],
 # Plan 006 (ADR-009): conflictos de SearchParameter con el mismo tipo y código.
 # Plan 009 (adopción de fhirpkg, §4.7): la traducción desde un fhirpkg.Context y los datos ya decididos.
 'AF1-fromcontext-loses-ig-parameters': [(F, '		for _, sp := range sps {\n			if err := b.add(', '		for _, sp := range sps {\n			if !strings.HasPrefix(sp.URL, "http://hl7.org/fhir/SearchParameter/") {\n				continue\n			}\n			if err := b.add(')],
 'AF2-step-table-swaps-two-rules': [(F, '	case fhirpkg.StepNotExperimental:\n		return searchindex.ConflictExperimental, nil\n	case fhirpkg.StepClosestBase:\n		return searchindex.ConflictClosestBase, nil', '	case fhirpkg.StepNotExperimental:\n		return searchindex.ConflictClosestBase, nil\n	case fhirpkg.StepClosestBase:\n		return searchindex.ConflictExperimental, nil')],
 'AF3-unknown-step-falls-to-a-default': [(F, '	return "", fmt.Errorf("unknown decision step %q", s)', '	return searchindex.ConflictUnresolved, nil')],
 'AF4-blocked-single-candidate-pair-is-lost': [(F, '		out = append(out, c)\n	}\n	sort.SliceStable(out', '		if len(c.URLs) > 1 {\n			out = append(out, c)\n		}\n	}\n	sort.SliceStable(out')],
 'AF5-fromdata-reorders-conflicts': [(DD, '		s.conflicts = append(s.conflicts, c)', '		s.conflicts = append([]searchindex.Conflict{c}, s.conflicts...)')],
 'AF6-fromdata-reorders-params': [(DD, '		s.params[t] = params', '		slices.Reverse(params)\n		s.params[t] = params')],
 'AF7-losing-candidate-lost-from-byurl': [(F, '			if have, ok := b.byURL[cd.URL]; ok && have.Version == cd.Version {', '			if i != cf.Winner {\n				continue\n			}\n			if have, ok := b.byURL[cd.URL]; ok && have.Version == cd.Version {')],
 'AF8-binding-system-lost': [(F, 'strength == bindingRequired && vs != ""', 'strength == bindingRequired && vs != "" && !strings.Contains(path, "currency")')],
 'AF9-unbounded-path-lost': [(F, 'max != 0 && max != 1 {', 'max != 0 && max != 1 && max != fhirpkg.Unbounded {')],
 'AF10-gendefs-omits-a-type': [(F, '	sort.Strings(types)\n	packages', '	sort.Strings(types)\n	types = slices.DeleteFunc(types, func(t string) bool { return t == "Bundle" })\n	packages')],
 'AF11-fingerprint-not-verified': [(DATA, '	if fp != d.Fingerprint {', '	if false && fp != d.Fingerprint {')],
 'AF12-duplicate-catalog-url-accepted': [(DD, '		if _, dup := s.byURL[sp.URL]; dup {', '		if _, dup := s.byURL[sp.URL]; dup && false {')],
 'AF13-two-versions-of-a-url-accepted': [(F, '		if prev.Version != sp.Version {', '		if false {')],
 'AF14-composite-closure-not-transitive': [(F, '				queue = append(queue, added)', '				_ = added')],
 'AF15-missing-component-is-an-error': [(F, 'errors.Is(err, fhirpkg.ErrNotFound) || errors.Is(err, fhirpkg.ErrUnresolved)', 'errors.Is(err, fhirpkg.ErrUnresolved)')],
 'AF16-abstract-types-dropped': [(F, '	types := slices.Concat(c.ResourceTypes(), c.AbstractResourceTypes())\n	sort.Strings(types)\n	packages', '	types := slices.Clone(c.ResourceTypes())\n	sort.Strings(types)\n	packages')],
 'AF17-searchparameters-shares-its-slice': [(DD, '	return cloneAll(s.params[resourceType])', '	return s.params[resourceType]')],
 'AF18-equal-ignores-bindings': [(DD, '		reflect.DeepEqual(s.arrays, o.arrays) &&\n		reflect.DeepEqual(s.bindings, o.bindings)', '		reflect.DeepEqual(s.arrays, o.arrays)')],
 'AF19-fingerprint-ignores-conflicts': [(DATA, '	n := d.normalized()\n	raw, err', '	n := d.normalized()\n	n.Conflicts = nil\n	raw, err')],
 'AF20-unresolved-candidate-fails-the-load': [(F, '			if errors.Is(err, fhirpkg.ErrUnresolved) {\n				// Un canónico', '			if false {\n				// Un canónico')],
 'AF21-unresolved-component-resolves-by-another-version': [(F, '		if have, ok := b.byURL[url]; ok && (!versioned || version == have.Version) {', '		if have, ok := b.byURL[url]; ok && false && (!versioned || version == have.Version) {')],
 'AF22-accessors-share-the-catalog-memory': [(DD, '	sp.Components = slices.Clone(sp.Components)\n	sp.Comparator', '	sp.Comparator')],
 'AF23-accessor-shares-base-slice': [(DD, '	sp.Base = slices.Clone(sp.Base)\n', '')],
 'AF24-contained-component-enters-the-catalog': [(F, '			if res.Fragment != "" || strings.Contains(comp.Definition, "#") {', '			if false {')],
 'M18-new-without-conflict-channel': [('extractor.go', '	x.checkConflicts()\n', '')],
 'M19-conflict-key-without-urls': [('extractor.go', 'urls: fmt.Sprintf("%q", urls)}', 'urls: ""}')],
 'M20-conflict-key-per-type': [('extractor.go', 'k := unsupportedKey{param: c.Code, urls: fmt.Sprintf("%q", urls)}', 'k := unsupportedKey{param: c.Code, urls: fmt.Sprintf("%q", urls), url: c.ResourceType}')],
 'M21-unsupported-order-ignores-urls': [('extractor.go', '		return slices.Compare(out[i].URLs, out[j].URLs) < 0', '		return false')],
 'M22-resolved-conflicts-in-unsupported': [('extractor.go', '		if c.Rule != ConflictUnresolved {\n			continue\n		}\n', '')],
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
 "R1f1-root-type-is-the-entry-containers": [("query/hierarchy.go", "start := hop{typ: etyp, id: ql.id", "start := hop{typ: el.typ, id: ql.id")],
 "R1f2-memo-ignores-the-start-type": [("query/hierarchy.go", "start.frag, start.typ, start.root, versioned}", "start.frag, \"\", start.root, versioned}")],
 "R1f3-hash-edge-reloads-the-current-container": [("query/hierarchy.go", "typ: c.typ, ver: c.version, judged: true}", "typ: c.typ, judged: true}"), ("query/hierarchy.go", "hop{typ: sc.typ, id: sc.id, scope: sc})", "hop{typ: sc.typ, id: sc.id, version: sc.ver})"), ("query/hierarchy.go", "if e.Kind == searchindex.KindContained {\n\t\t\t\t// `#` es", "if false {\n\t\t\t\t// `#` es")],
 "R1f4-qualified-entry-from-a-contained-is-followed": [("query/hierarchy.go", "!ok || e.Kind != searchindex.KindContained && m.invalidQualified(el) {", "!ok {")],
 "R1f5-dangling-parent-satisfies-a-pinned-version": [("query/hierarchy.go", "set.name(hp.typ, hp.id, hp.frag)\n\t\t\t\t\tincompletef(\"%s/%s does not exist", "set.add(hp.typ, hp.id, hp.version, hp.frag)\n\t\t\t\t\tincompletef(\"%s/%s does not exist")],
 "R1f6-child-is-read-from-a-fallback-version": [("query/hierarchy.go", "if got[0].Fallback {", "if false {"), ("query/hierarchy.go", "if hp.frag != \"\" {\n\t\t\t\t\t// El hijo de una versión", "if false {\n\t\t\t\t\t// El hijo de una versión")],
 "R1f7-unverified-empty-fragment-edge-is-plain": [("query/include.go", "frags, plain = canonicalEdgeFragments(e.From, c.req)", "frags, plain = canonicalEdgeFragments(e.From, c.req)\n\t\t\t\t\tplain = plain || len(frags) == 0")],
 "R1f8-node-budget-is-checked-after-the-batch": [("query/hierarchy.go", "len(asked)-1 > maxNodes {", "len(visited) > maxNodes {")],
 "R1f9-external-literal-ignores-the-fragment": [("query/match.go", "return withFragment(e.URL, e.Fragment) == withFragment(q.URL, q.Fragment) && (q.Version == \"\" || e.Version == q.Version)", "if e.Fragment != \"\" && q.Kind == searchindex.KindCanonical && q.Version == \"\" && q.Fragment != \"\" {\n\t\t\treturn e.URL == q.URL+\"#\"+q.Fragment\n\t\t}\n\t\treturn e.URL == q.URL && e.Version == q.Version")],
 "R1f11-missing-canonicals-is-silent-for-a-child-lookup": [("query/include.go", "if !direct && !hasCanonical && url", "if false && !direct && !hasCanonical && url")],
 "R1f12-fragment-follows-the-current-container": [("query/matchchain.go", "version := loc.version\n\tif m.current {\n\t\tversion = \"\"\n\t}", "version := \"\""), ("query/include.go", "req: GetRequest{Type: loc.typ, ID: loc.id, Version: loc.version}, frag: loc.frag", "req: GetRequest{Type: loc.typ, ID: loc.id}, frag: loc.frag")],
"R2f1-hash-above-has-no-judged-version": [("query/hierarchy.go", "el.version = m.container.version\n", "el.version = \"\"\n"), ("query/hierarchy.go", "unknown := self && f.Modifier != modBelow && versioned && version == \"\"", "unknown := false")],
"R2f2-sibling-reached-by-an-edge-is-not-a-member": [("query/hierarchy.go", "if level > 0 && sc.known {", "if false {")],
"R2f3-pinned-query-drops-a-missing-fragment": [("query/hierarchy.go", "if !hp.root && versioned && hp.version != \"\" && hp.frag == \"\" {", "if !hp.root && versioned && hp.version != \"\" {"), ("query/hierarchy.go", "if versioned && hp.version != \"\" && hp.frag == \"\" {\n\t\t\t\t\tcontinue\n", "if versioned && hp.version != \"\" {\n\t\t\t\t\tcontinue\n")],
"R2f4-external-literal-compares-the-history-version-twice": [("query/match.go", "(q.Version == \"\" || e.Version == q.Version)", "e.Version == q.Version"), ("query/match.go", "return withFragment(e.URL, e.Fragment) == withFragment(qu, qf) && qv == \"\"", "return e.URL == qu && qv == \"\" && qf == \"\"")],
"R2f5-hash-without-identity-is-false": [("query/hierarchy.go", "if self && !ok {", "if false {")],
"R2f6-hash-scope-loses-the-judged-version": [("query/hierarchy.go", "typ: c.typ, ver: c.version, judged: true}", "typ: c.typ, judged: true}")],
"R2f7-two-children-read-their-container-twice": [("query/hierarchy.go", "; ok || asked[r] {", "; ok {")],
"R3f1-hash-version-is-applied-after-the-equality": [("query/hierarchy.go", "if self && versioned {\n\t\tel.version = m.container.version\n\t}\n\t", ""), ("query/hierarchy.go", "typ, id, version, frag = el.typ, el.id, el.version, el.frag\n", "typ, id, version, frag = el.typ, el.id, el.version, el.frag\n\t\t\tif self {\n\t\t\t\tversion = m.container.version\n\t\t\t}\n")],
"R3f2-unidentified-container-of-another-type-is-indeterminate": [("query/hierarchy.go", "if ql.typ != \"\" && ql.typ != typ {", "if false {")],
"R3f2b-edge-back-to-the-unidentified-container-is-incomplete": [("query/hierarchy.go", "if !sc.known && !(start.scope == sc && start.cid == \"\") {", "if !sc.known {")],
"R3f3-pinned-query-drops-a-missing-container": [("query/hierarchy.go", "if !hp.root && versioned && hp.version != \"\" && hp.frag == \"\" {", "if !hp.root && versioned && hp.version != \"\" {")],
"R3f4a-starting-contained-is-a-member": [("query/hierarchy.go", "if level > 0 && sc.known {", "if sc.known {")],
"R3f4b-sibling-loses-the-container-version": [("query/hierarchy.go", "set.add(sc.typ, sc.id, sc.ver, hp.cid)", "set.name(sc.typ, sc.id, hp.cid)")],
}

# Plan 010a: el parser de consulta y los datos nuevos de la 010a.
muts.update({
 "QY1-comparator-ignored": [("query/parse.go", '	if !slices.Contains(sp.Comparator, prefix) {', '	if false {')],
 "QY2-empty-comparator-means-all": [("query/parse.go", '	if !slices.Contains(sp.Comparator, prefix) {', '	if len(sp.Comparator) > 0 && !slices.Contains(sp.Comparator, prefix) {')],
 "QY3-ap-not-a-prefix": [("queryrules.go", '"sa", "eb", "ap"}', '"sa", "eb"}')],
 "QY4-exponent-rule-of-the-other-version": [("queryvalue.go", 'if rules.exponentShift && exp > 0 {', 'if !rules.exponentShift && exp > 0 {')],
 "QY5-no-implicit-precision": [("queryvalue.go", 'half := decimal.New(5, int32(exp)-1) // 0,5 · 10^exp', 'half := decimal.Zero')],
 "QY6-ap-number-twenty-percent": [("queryvalue.go", 'delta := n.Value.Abs().Shift(-1)', 'delta := n.Value.Abs().Div(decimal.NewFromInt(5))')],
 "QY7-ap-date-twenty-percent": [("query/parse.go", 'new(big.Int).Abs(d), big.NewInt(10))', 'new(big.Int).Abs(d), big.NewInt(5))')],
 "QY8-fractional-seconds-in-every-version": [("queryvalue.go", 'if !rules.fractionalSeconds {', 'if !rules.fractionalSeconds && false {')],
 "QY9-missing-other-value-is-false": [("query/parse.go", '		return nil, nil, fmt.Errorf("%w: %q", ErrInvalidMissing, prm.Value)', '		f.Missing = new(bool)\n		return f, nil, nil')],
 "QY10-any-modifier-on-reference-is-a-type": [("query/parse.go", 'case sp.Type == tReference && slices.Contains(sp.Targets, mod):', 'case sp.Type == tReference:')],
 "QY12-error-modifier-accepted": [("query/parse.go", '			case stateError:\n', '			case stateError + 100:\n')],
 "QY13-unknown-key-lost": [("query/parse.go", '			q.Unknown = append(q.Unknown, *unk)', '			_ = unk')],
 "QY14-error-key-lost": [("query/parse.go", '			q.Errors = append(q.Errors, KeyError{Pos: i, Key: prm.Key, Err: err})\n		case unk', '			_ = err\n		case unk')],
 "QY15-errors-not-joined": [("query/parse.go", '	return errors.Join(all...)', '	return errors.Join(all[:1]...)')],
 "QY16-base-ignored": [("query/parse.go", '		q.Base = append(q.Base, strings.TrimRight(b, "/"))', '		_ = b')],
 "QY17-prefix-uppercase-accepted": [("queryvalue.go", "s[0] < 'a' || s[0] > 'z' || s[1] < 'a'", "s[1] < 'a'")],
 "QY18-reference-display-not-extracted": [("adr001.go", 'display, _ := val.ReadString("display")', 'display, _ := "", false')],
 "QY19-assigner-display-not-extracted": [("adr001.go", 'tok.AssignerDisplay, _ = assigner.ReadString("display")', 'tok.AssignerDisplay, _ = assigner.ReadString("no-such-key")')],
 "QY20-warning-kind-always-note": [("warning.go", 'Value: value, Kind: kindOfReason(reason)}', 'Value: value, Kind: WarningNote}')],
 "QY21-evaluation-error-is-no-value": [("warning.go", 'strings.HasPrefix(reason, reasonUnresolvedPrefix):\n\t\treturn WarningIncomplete', 'strings.HasPrefix(reason, reasonUnresolvedPrefix):\n\t\treturn WarningNoValue')],
 "QY22-display-only-reference-has-no-entry": [("adr001.go", '	case display != "":\n		// Solo display', '	case display != "" && false:\n		// Solo display')],
 "QY24-r5-modifiers-in-r4": [("query/rules.go", '	case strings.HasPrefix(fhirVersion, "4.0."), strings.HasPrefix(fhirVersion, "4.3."):', '	case strings.HasPrefix(fhirVersion, "4.0."):')],
 "QY25-or-splits-escaped-comma": [("query/escape/escape.go", '	return splitUnescaped(s, \',\', -1)', '	return strings.Split(s, ",")')],
 "QY26-bare-pipe-token-accepted": [("queryvalue.go", 'if parts[0] == "" && parts[1] == "" {', 'if false {')],
 "QY27-tenant-zone-ignored": [("query/parse.go", 'r, err := dv.Range(p.cfg.loc)', 'r, err := dv.Range(time.UTC)')],
 "QY28-sampled-unreadable-as-no-data": [("warning.go", 'reasonSampledUnreadable: ', 'reasonSampledUnreadable: WarningNoValue, // ')],
 "QY29-zone-minutes-unchecked": [("queryvalue.go", 'if m > 59 || h > 14 || (h == 14 && m != 0) {', 'if h > 14 || (h == 14 && m != 0) {')],
 "QY30-approx-date-duration-overflow": [("query/parse.go", 'return time.Unix(sec.Int64(), nsec.Int64()).In(t.Location())', '_, _ = sec, nsec; return t.Add(time.Duration(delta.Int64()))')],
 "QY31-approx-number-rounds": [("queryvalue.go", 'delta := n.Value.Abs().Shift(-1)', 'delta := n.Value.Abs().Div(decimal.NewFromInt(10))')],
 "QY32-all-resource-params-unknown": [("query/parse.go", 'if allResourceParameters[code] {', 'if allResourceParameters[code] && false {')],
 "QY33-of-type-empty-system-accepted": [("queryvalue.go", 'parts[0] == "" || parts[1] == "" || parts[2] == ""', 'parts[1] == "" || parts[2] == ""')],
 "QY34-all-resource-fallback-before-conflicts": [("query/parse.go", '\t// Después de los conflictos: uno sin resolver conserva ErrAmbiguous (D4).\n\tif allResourceParameters[code] {\n\t\treturn nil, nil, fmt.Errorf("%w: %s has no definition in this FHIR version", ErrUnsupportedParameter, code)\n\t}\n', ''), ("query/parse.go", '\tfor _, c := range p.defs.Conflicts() {\n\t\tif c.ResourceType == p.rt && c.Code == code && c.Rule == searchindex.ConflictUnresolved {', '\tif allResourceParameters[code] {\n\t\treturn nil, nil, fmt.Errorf("%w: %s has no definition in this FHIR version", ErrUnsupportedParameter, code)\n\t}\n\tfor _, c := range p.defs.Conflicts() {\n\t\tif c.ResourceType == p.rt && c.Code == code && c.Rule == searchindex.ConflictUnresolved {')],
 "QY35-quantity-approx-dropped": [("query/parse.go", 'Approx: *approxNumber(qv.Number, prefix)}', 'Approx: *approxNumber(qv.Number, "")}')],
})

# Plan 010b, parte A: query.Match. Cada una la detecta un test de TestSpecMatch*, TestModifierMatrix, TestNoSilentWideningMatch o TestMatchMetamorphic*.
muts.update({
 "MT1-date-ge-as-gt": [('query/matchnum.go', '\t\treturn gt || eq\n', '\t\treturn gt\n')],
 "MT2-date-sa-as-gt": [('query/matchnum.go', '\t\treturn !t.OpenStart && !t.Start.Before(s.End)\n', '\t\treturn gt\n')],
 "MT3-number-ge-as-gt": [('query/matchnum.go', '\t\treturn t.hi.inf || hiVsS > 0 || isPoint(t, q.s)\n', '\t\treturn t.hi.inf || hiVsS > 0\n')],
 "MT4-token-system-ignored": [('query/match.go', '\treturn e.System == t.System && same(e.Code, t.Code)\n}', '\treturn same(e.Code, t.Code)\n}')],
 "MT5-not-with-the-other-versions-rule": [('query/match.go', '\tcase m.rules.notNegatesSet && f.Modifier == modNot:', '\tcase !m.rules.notNegatesSet && f.Modifier == modNot:')],
 "MT6-missing-true-matches-a-present-parameter": [('query/match.go', '\t\treturn m.present(f) != *f.Missing, nil', '\t\treturn !m.present(f) || *f.Missing, nil')],
 "MT7-type-modifier-ignored": [('query/match.go', '\t\ttypeMod != "" && typeMod != e.typ:', '\t\tfalse:')],
 "MT8-exact-lowercased": [('query/match.go', '\t\treturn e.Exact == v.String.Text\n', '\t\treturn strings.EqualFold(e.Exact, v.String.Text)\n')],
 "MT9-contains-as-prefix": [('query/match.go', 'return v.String.Normalized != "" && strings.Contains(e.Normalized, v.String.Normalized)', 'return v.String.Normalized != "" && strings.HasPrefix(e.Normalized, v.String.Normalized)')],
 "MT10-composite-across-entries": [('query/match.go', 'return m.composite(ix.Composites[f.Code][i], v) })', 'var all searchindex.Composite; for _, c := range ix.Composites[f.Code] { if all.Components == nil { all.Components = make([][]searchindex.Value, len(c.Components)) }; for j := range c.Components { all.Components[j] = append(all.Components[j], c.Components[j]...) } }; return m.composite(all, v) })')],
 "MT11-no-terminology-is-true": [('query/match.go', '\t\treturn false, fmt.Errorf("%w: %s", ErrNoTerminology, f.Key)', '\t\treturn true, nil')],
 "MT12-warning-ignored-in-missing": [('query/match.go', '\tif err := m.complete(f.Code); err != nil {', '\tif err := m.complete(f.Code); err != nil && f.Missing == nil {')],
 "MT13-not-in-with-incomplete": [('query/match.go', '\tif err := m.complete(f.Code); err != nil {', '\tif err := m.complete(f.Code); err != nil && f.Modifier != modNotIn {')],
 "MT14-not-with-incomplete": [('query/match.go', '\tif err := m.complete(f.Code); err != nil {', '\tif err := m.complete(f.Code); err != nil && f.Modifier != modNot {')],
 "MT15-base-ignored-in-match": [('query/match.go', '\t\tif b == url {', '\t\tif b == url || true {')],
 "MT16-positive-accepted-on-incomplete": [('query/match.go', '\tif err := m.complete(f.Code); err != nil {', '\tif err := m.complete(f.Code); err != nil && (f.Missing != nil || f.Modifier == modNot || f.Modifier == modNotIn) {')],
 "MT17-note-read-as-incomplete": [('query/match.go', '\t\tcase searchindex.WarningNoValue, searchindex.WarningNote:', '\t\tcase searchindex.WarningNoValue:')],
 "MT18-no-value-read-as-incomplete": [('query/match.go', '\t\tcase searchindex.WarningNoValue, searchindex.WarningNote:', '\t\tcase searchindex.WarningNote:')],
 "MT19-incomplete-read-as-no-value": [('query/match.go', '\t\tcase searchindex.WarningNoValue, searchindex.WarningNote:', '\t\tcase searchindex.WarningNoValue, searchindex.WarningNote, searchindex.WarningIncomplete:')],
 "MT20-reference-id-as-suffix": [('query/match.go', '\tcase q.id != e.id,\n', '\tcase !strings.HasSuffix(e.id, q.id),\n')],
 "MT21-open-end-treated-as-closed": [('query/matchnum.go', '\tgt := t.OpenEnd || t.End.After(s.End)\n', '\tgt := t.End.After(s.End)\n')],
 "MT22-quantity-unit-ignored": [('query/matchnum.go', '\tcase !q.HasCode:\n\t\treturn true\n', '\tcase true:\n\t\treturn true\n')],
 "MT23-quantity-comparator-ignored": [('query/matchnum.go', '\tif e.Comparator == "" {\n\t\treturn pointInterval(v), nil', '\tif true {\n\t\treturn pointInterval(v), nil')],
 "MT24-unversioned-matches-versioned-in-r4": [('query/matchrules.go', '\tfamilyR4: {notNegatesSet: true, linkedPatients: true},', '\tfamilyR4: {notNegatesSet: true, linkedPatients: true, unversionedMatchesVersioned: true},')],
 "MT25-assigner-display-in-r4-text": [('query/matchrules.go', '\tfamilyR4: {notNegatesSet: true, linkedPatients: true},', '\tfamilyR4: {notNegatesSet: true, linkedPatients: true, assignerInText: true},')],
 "MT26-uri-by-segments-in-r4": [('query/matchrules.go', '\tfamilyR4: {notNegatesSet: true, linkedPatients: true},', '\tfamilyR4: {notNegatesSet: true, linkedPatients: true, uriBySegments: true},')],
 "MT27-absolute-query-matches-versioned-relative": [('query/match.go', '\treturn m.current || (m.rules.unversionedMatchesVersioned && qRelative)', '\treturn m.current || m.rules.unversionedMatchesVersioned')],
 "MT28-of-type-value-ignored": [('query/match.go', '\t\tif v.OfType == nil || e.Code != v.OfType.Value {', '\t\tif v.OfType == nil {')],
 "MT29-canonical-unit-ignored": [('query/matchnum.go', '\t\tif b.Canonical == nil || b.Canonical.Code != code {', '\t\tif b.Canonical == nil || b.Canonical.Code != code && false {')],
 "MT30-ap-date-uses-the-value-range": [('query/matchnum.go', '\t\ta := q.Approx\n', '\t\ta := q.Range\n')],
 "MT31-empty-normalized-string-matches-all": [('query/match.go', 'return v.String.Normalized != "" && strings.HasPrefix(e.Normalized, v.String.Normalized)', 'return strings.HasPrefix(e.Normalized, v.String.Normalized)')],
 "MT32-not-in-without-negation": [('query/match.go', '(f.Modifier == modNot || f.Modifier == modNotIn)', '(f.Modifier == modNot)')],
 "MT33-below-reference-needs-version": [('query/match.go', 'return eu == qu && ef == qf && (qv == "" || searchindex.CanonicalVersionCovers(qv, ev))', 'return eu == qu && ef == qf && ev == ""')],
 "MT34-subsumes-direction-swapped": [('query/match.go', 'return m.cfg.term.Subsumes(m.cfg.ctx, e.System, t.Code, e.Code)\n\t}', 'return m.cfg.term.Subsumes(m.cfg.ctx, e.System, e.Code, t.Code)\n\t}')],
 "MT35-any-failing-or-value-is-an-error": [('query/match.go', '\t\tout = anyTrue\n\t\tif !out && len(errs) > 0 {', '\t\tout = anyTrue\n\t\tif len(errs) > 0 {')],
 # Plan 010b, parte B: las que solo ve TestMatchOracle o TestRoundTrip (el oráculo sobre los ejemplos oficiales y los generados).
 "MT36-token-code-compared-on-display": [('query/match.go', '\tcase !t.HasSystem: // code\n\t\treturn same(e.Code, t.Code)', '\tcase !t.HasSystem: // code\n\t\treturn same(e.Code, t.Code) || e.Display == t.Code')],
 "MT37-quantity-system-ignored": [('query/matchnum.go', '\t\treturn e.System == q.System && e.Code == q.Code\n', '\t\treturn e.Code == q.Code\n')],
 "MT38-date-eq-ignores-the-end-of-the-value": [('query/matchnum.go', 'eq := !t.OpenStart && !t.OpenEnd && !t.Start.Before(s.Start) && !t.End.After(s.End)', 'eq := !t.OpenStart && !t.OpenEnd && !t.Start.Before(s.Start) && t.Start.Before(s.End)')],
 "MT39-number-eq-without-implicit-range": [('query/matchnum.go', '\teq := within(q, t)\n', '\teq := t.lo.v.Cmp(q.s) == 0 && t.hi.v.Cmp(q.s) == 0\n')],
 "MT40-reference-type-ignored": [('query/match.go', '\t\tq.typ != "" && q.typ != e.typ,\n', '\t\tfalse,\n')],
 "MT41-only-the-first-entry-is-read": [('query/match.go', '\tfor i := 0; i < n; i++ {\n\t\tok, err := f(i)', '\tfor i := 0; i < n && i < 1; i++ {\n\t\tok, err := f(i)')],
 "MT42-quantity-unit-text-ignored": [('query/matchnum.go', '\treturn e.Code == q.Code || e.Unit == q.Code\n', '\treturn e.Code == q.Code\n')],
 "MT43-canonical-version-ignored": [('query/match.go', 'return eu == qu && ef == qf && m.sameVersion(qv, ev)', '_ = ev\n\t\treturn eu == qu && ef == qf')],
 "MT44-canonical-quantity-foreign-system-converted": [('query/matchnum.go', '!q.HasSystem || q.System != types.UCUMSystem', '!q.HasSystem || (q.System != types.UCUMSystem && q.System == "")')],
 "MT45-canonical-quantity-without-system-converted": [('query/matchnum.go', '!q.HasSystem || q.System != types.UCUMSystem', 'q.HasSystem && q.System != types.UCUMSystem')],
 "MT46-approx-lower-endpoint-ignores-open": [('query/matchnum.go', 'return c < 0 || (c == 0 && lo.closed)', 'return c <= 0')],
 "MT47-approx-upper-endpoint-ignores-open": [('query/matchnum.go', 'return c > 0 || (c == 0 && hi.closed)', 'return c >= 0')],
 "MT48-canonical-quantity-approx-dropped": [('query/matchnum.go', '\tvar nq numQuery\n\tvar code string\n', '\tif prefix == "ap" {\n\t\treturn false, nil\n\t}\n\tvar nq numQuery\n\tvar code string\n')],
 "MT49-string-token-case-sensitive": [('query/match.go', 'if searchindex.TokenCaseInsensitive(e.Kind) {', 'if false && searchindex.TokenCaseInsensitive(e.Kind) {')],
 "MT50-code-token-case-insensitive": [('adr001.go', 'func TokenCaseInsensitive(kind string) bool { return kind == typeString }', 'func TokenCaseInsensitive(kind string) bool { return kind == typeString || kind == "code" }')],
 "MT51-canonical-with-query-rejected": [('queryvalue.go', 'return validAbsoluteURL(s) && strings.ContainsAny(s, "?#")', 'return validAbsoluteURL(s) && strings.ContainsAny(s, "?#") && false')],
 "MT52-url-without-host-accepted-as-canonical": [('queryvalue.go', 'return host != "" && host != "[]"', 'return host != "[]"')],
 "MT53-below-canonical-without-version-rejected": [('query/parse.go', 'mod == modBelow && rv.Reference.Kind != searchindex.KindAbsolute && rv.Reference.Kind != searchindex.KindCanonical:', 'mod == modBelow && rv.Reference.Kind != searchindex.KindAbsolute:')],
 "MT54-not-in-negates-the-set": [('query/match.go', '\tcase m.rules.notNegatesSet && f.Modifier == modNot:', '\tcase m.rules.notNegatesSet:')],
 "MT55-not-in-or-is-false": [('query/match.go', '\tnegated := f.Param.Type == tToken &&', '\tif f.Modifier == modNotIn && len(f.Values) > 1 {\n\t\treturn false, nil\n\t}\n\tnegated := f.Param.Type == tToken &&')],
 "MT56-uri-empty-segments-collapsed": [('query/match.go', 'p, c := strings.TrimSuffix(pp, "/"), strings.TrimSuffix(cp, "/")', 'p, c := strings.TrimRight(pp, "/"), strings.TrimRight(cp, "/")')],
 "MT57-boolean-in-allowed-in-r5": [('query/matchrules.go', 'uriBySegments: true, inNeedsValueSet: true, pipeForbiddenOnID: true}', 'uriBySegments: true, pipeForbiddenOnID: true}')],
 "MT58-boolean-in-rejected-in-r4": [('query/matchrules.go', '\tfamilyR4: {notNegatesSet: true, linkedPatients: true},', '\tfamilyR4: {notNegatesSet: true, linkedPatients: true, inNeedsValueSet: true},')],
 "MT59-boolean-not-in-allowed": [('query/match.go', '(f.Modifier == modIn || f.Modifier == modNotIn) {\n\t\t// R5', '(f.Modifier == modIn) {\n\t\t// R5')],
 "MT60-token-boolean-predicate-false": [('adr001.go', 'case typeCoding, typeCodeableConcept, typeCodeableReference, typeCode:\n\t\treturn true', 'case typeCoding, typeCodeableConcept, typeCodeableReference, typeCode:\n\t\treturn false')],
 "MT61-url-scheme-unchecked": [('queryvalue.go', 'if !ok || !validURLScheme(scheme) {', 'if !ok || scheme == "" {')],
 "MT62-url-scheme-starts-with-digit": [('queryvalue.go', 'if !alpha && (i == 0 || !(c >= ', 'if !alpha && (i < 0 || !(c >= ')],
 "MT63-url-scheme-allows-underscore": [('queryvalue.go', "c == '+' || c == '-' || c == '.'", "c == '+' || c == '-' || c == '.' || c == '_'")],
})

muts.update({
 # Plan 010b, ronda 3 (§6.19).
 "MT64-value-set-token-codeable-concept-rejected": [('adr001.go', 'case typeCoding, typeCodeableConcept, typeCodeableReference, typeCode:\n\t\treturn true', 'case typeCoding, typeCodeableReference, typeCode:\n\t\treturn true')],
 "MT65-identifier-targets-a-value-set": [('adr001.go', 'case typeCoding, typeCodeableConcept, typeCodeableReference, typeCode:\n\t\treturn true', 'case typeCoding, typeCodeableConcept, typeCodeableReference, typeCode, typeIdentifier:\n\t\treturn true')],
 "MT66-contactpoint-targets-a-value-set": [('adr001.go', 'case typeCoding, typeCodeableConcept, typeCodeableReference, typeCode:\n\t\treturn true', 'case typeCoding, typeCodeableConcept, typeCodeableReference, typeCode, typeContactPoint:\n\t\treturn true')],
 "MT67-id-pipe-forbidden-in-every-version": [('adr001.go', '\tcase typeID:\n\t\treturn withID', '\tcase typeID:\n\t\treturn true')],
 "MT68-id-pipe-allowed-in-r5": [('adr001.go', '\tcase typeID:\n\t\treturn withID', '\tcase typeID:\n\t\treturn false')],
 "MT69-boolean-pipe-allowed": [('adr001.go', 'case typeContactPoint, typeURI, typeBoolean:', 'case typeContactPoint, typeURI:')],
 "MT70-contactpoint-pipe-allowed": [('adr001.go', 'case typeContactPoint, typeURI, typeBoolean:', 'case typeURI, typeBoolean:')],
 "MT71-pipe-without-system-allowed": [('query/match.go', 'if v.Token == nil || !v.Token.HasSystem {', 'if v.Token == nil || v.Token.System == "" {')],
 "MT72-validation-short-circuits-with-the-and": [('query/contained.go', '\tfor _, f := range q.Filters {\n\t\tif err := m.validate(f); err != nil {', '\tfor _, f := range q.Filters {\n\t\tif ok, _ := m.filter(f); !ok {\n\t\t\tbreak\n\t\t}\n\t\tif err := m.validate(f); err != nil {')],
 "MT73-uri-query-compared-as-path": [('query/match.go', '\tif pt != ct {', '\tif false && pt != ct {')],
 "MT74-uri-child-trailing-slash-kept": [('query/match.go', 'p, c := strings.TrimSuffix(pp, "/"), strings.TrimSuffix(cp, "/")', 'p, c := strings.TrimSuffix(pp, "/"), cp')],
 "MT75-uri-fragment-is-path": [('query/match.go', 'strings.IndexAny(u, "?#"); i >= 0 {', 'strings.IndexAny(u, "?"); i >= 0 {')],
 "MT76-canonical-history-suffix-is-a-version": [('query/match.go', 'qu, qv, qf := q.URL, "", ""', 'qu, qv, qf := q.URL, q.Version, ""')],
 "MT77-versioned-canonical-url-unchecked": [('queryvalue.go', 'if !validCanonicalURL(parts[0]) {', 'if false && !validCanonicalURL(parts[0]) {')],
 "MT78-authority-userinfo-kept": [('queryvalue.go', 'if i := strings.LastIndex(rest, "@"); i >= 0 {', 'if i := strings.LastIndex(rest, "@"); i >= 0 && false {')],
 "MT79-authority-port-kept": [('queryvalue.go', '} else if i := strings.LastIndex(rest, ":"); i >= 0 {', '} else if i := strings.LastIndex(rest, ":"); i >= 0 && false {')],
 "MT80-empty-ip-literal-host-accepted": [('queryvalue.go', 'end > 0 {', 'end > 1 {')],
 "MT81-absolute-reference-without-host-accepted": [('queryvalue.go', 'r.Kind == KindAbsolute && strings.Contains(text, "://") && !validAbsoluteURL(text)', 'false && r.Kind == KindAbsolute && strings.Contains(text, "://") && !validAbsoluteURL(text)')],
 "MT82-number-le-closed-endpoint": [('query/matchnum.go', '\t\treturn t.lo.inf || loVsS < 0 || isPoint(t, q.s)\n', '\t\treturn t.lo.inf || loVsS < 0 || (loVsS == 0 && t.lo.closed)\n')],
 "MT83-point-ignores-the-upper-end": [('query/matchnum.go', ' && t.lo.v.Cmp(s) == 0 && t.hi.v.Cmp(s) == 0', ' && t.lo.v.Cmp(s) == 0')],
 "MT84-not-in-reads-the-last-value-only": [('query/match.go', '\t\tcase ok:\n\t\t\tanyTrue = true\n', '\t\tcase ok:\n\t\t\tanyTrue = true\n\t\t\tanyFalse = false\n')],
 "MT85-in-needs-a-value-set-in-r4": [('query/matchrules.go', '\tfamilyR4: {notNegatesSet: true, linkedPatients: true},', '\tfamilyR4: {notNegatesSet: true, linkedPatients: true, inNeedsValueSet: true, pipeForbiddenOnID: true},')],
})

# Plan 011a (§4.6): cadenas, _has, contenidos y compartimentos.
muts.update({
 "CH1-chain-drops-the-type": [('query/chain.go', '\t\tcandidates = []string{typ}', '\t\tcandidates = sp.Targets')],
 "CH2-chain-keeps-the-first-target": [('query/chain.go', '\t\ttargets = append(targets, ChainTarget{ResourceType: t, Next: *next})', '\t\ttargets = append(targets, ChainTarget{ResourceType: t, Next: *next})\n\t\tbreak')],
 "CH3-chain-without-target-is-unknown": [('query/chain.go', '\t\treturn nil, nil, fmt.Errorf("%w: no target type of %s defines %q", ErrInvalidValue, code, rest)', '\t\treturn nil, &Unknown{Pos: pos, Key: prm.Key, Code: code}, nil')],
 "CH4-mixed-form-targets-by-the-next-code": [('query/chain.go', '\tif !slices.Contains(ref.Targets, p.rt) {', '\tif false && !slices.Contains(ref.Targets, p.rt) {')],
 "CH5-hash-resolves-as-a-contained": [('query/matchchain.go', '\tif e.ID == "" {\n\t\treturn target{typ: c.typ, m: m.sub(c.res, c.self, c)}, true, nil\n\t}', '\tif e.ID == "" {\n\t\treturn target{}, false, nil\n\t}')],
 "CH6-contained-not-indexed-is-no-contained": [('query/matchchain.go', '\tif !c.res.ContainedIndexed {\n\t\treturn target{}, false, fmt.Errorf("%w: the Result was indexed without its contained resources, #%s cannot be followed"', '\tif false && !c.res.ContainedIndexed {\n\t\treturn target{}, false, fmt.Errorf("%w: the Result was indexed without its contained resources, #%s cannot be followed"')],
 "CH7-referencing-without-base": [('query/matchchain.go', 'h.ResourceType, h.Param.Code, m.self.typ, m.self.id, m.base)', 'h.ResourceType, h.Param.Code, m.self.typ, m.self.id, nil)')],
 "CH8-compartment-hop-with-the-historical-version": [('query/matchchain.go', '\t\t// La pertenencia a un compartimento solo mira versiones actuales (D7).\n\t\tversion = ""\n\t}\n\tfound, err :=', '\t\t// La pertenencia a un compartimento solo mira versiones actuales (D7).\n\t\t_ = version\n\t}\n\tfound, err :=')],
 "CH9-linked-rule-by-the-rows": [('query/matchchain.go', '!cur.rules.linkedPatients || c.Def.URL != searchindex.PatientCompartmentURL', '!cur.rules.linkedPatients || len(c.Def.Params[c.Def.Code]) == 0')],
 "CH10-linked-rule-by-the-code": [('query/matchchain.go', '!cur.rules.linkedPatients || c.Def.URL != searchindex.PatientCompartmentURL', '!cur.rules.linkedPatients || c.Def.Code != "Patient"')],
 "CH11-nested-has-with-the-outer-identity": [('query/matchchain.go', 'sub := m.sub(x.Result, xs, &container{typ: x.Type, res: x.Result, self: xs, version: x.Version})', '_ = xs\n\t\tsub := m.sub(x.Result, m.self, &container{typ: x.Type, res: x.Result, self: m.self, version: x.Version})')],
 "CH12-not-applied-outside-the-chain": [('query/matchchain.go', '\t\t\tok, err := t.m.eval(ct.Next)\n', '\t\t\tnx := ct.Next\n\t\t\tneg := nx.Modifier == modNot\n\t\t\tif neg {\n\t\t\t\tnx.Modifier = ""\n\t\t\t}\n\t\t\tok, err := t.m.eval(nx)\n\t\t\tif neg && err == nil {\n\t\t\t\treturn !ok, nil\n\t\t\t}\n')],
 "CH13-has-ignores-the-param": [('query/resources.go', '// Add guarda una versión de un recurso.', 'func allRefs(m map[string][]searchindex.Reference) []searchindex.Reference {\n\tvar out []searchindex.Reference\n\tfor _, rs := range m {\n\t\tout = append(out, rs...)\n\t}\n\treturn out\n}\n\n// Add guarda una versión de un recurso.'), ('query/resources.go', 'for _, e := range cur.Result.Index.References[param] {', 'for _, e := range allRefs(cur.Result.Index.References) {')],
 "CH14-has-ignores-incomplete": [('query/matchchain.go', '\tif refs.Incomplete {\n\t\terrs = append(errs, fmt.Errorf("%w: %s.%s of other resources may be incomplete", ErrIndeterminate, h.ResourceType, h.Param.Code))', '\tif false && refs.Incomplete {\n\t\terrs = append(errs, fmt.Errorf("%w: %s.%s of other resources may be incomplete", ErrIndeterminate, h.ResourceType, h.Param.Code))')],
 "CH15-contained-resolved-in-the-outer-container": [('query/matchchain.go', 'return target{typ: r.Type, m: m.sub(r.Result, self, &container{typ: r.Type, res: r.Result, self: self, version: r.Version})}, true, nil', '_ = self\n\treturn target{typ: r.Type, m: m.sub(r.Result, self, m.container)}, true, nil')],
 "CH16-compartment-without-the-type": [('query/compartment.go', '\tvalue := def.Code + "/" + req.id', '\tvalue := req.id')],
 "CH17-compartment-self-without-the-id": [('query/matchchain.go', 'if c.Self && !m.self.contained && m.self.typ == c.Def.Code && m.self.id == id {', 'if c.Self && !m.self.contained && m.self.typ == c.Def.Code {')],
 "CH18-def-always": [('query/compartment.go', '\tc := &Compartment{Def: def, ID: req.id, Self: root}', '\tc := &Compartment{Def: def, ID: req.id, Self: true}')],
 "CH19-def-never": [('query/compartment.go', '\t\t\tc.Self = true\n\t\t\tcontinue', '\t\t\tcontinue')],
 "CH20-linked-patients-in-r5": [('query/matchrules.go', '\tfamilyR5: {qualifiedContained: true, partialCanonicalVersion: true, includeWildcard: true, aboveCanonicalNeedsScheme: true, implicitRoot: true,', '\tfamilyR5: {qualifiedContained: true, partialCanonicalVersion: true, includeWildcard: true, aboveCanonicalNeedsScheme: true, linkedPatients: true, implicitRoot: true,')],
 "CH21-linked-patients-not-in-r4": [('query/matchrules.go', '\tfamilyR4: {notNegatesSet: true, linkedPatients: true},', '\tfamilyR4: {notNegatesSet: true},')],
 "CH22-compartment-unresolved-param-skipped": [('query/compartment.go', '\t\t\treturn nil, fmt.Errorf("%w: param %q of %s is not a parameter of %s", ErrInvalidCompartment, prm, p.rt, p.rt)', '\t\t\tcontinue')],
 "CH23-external-reference-followed-as-local": [('query/match.go', '\t\tif !ok || !m.isBase(base) {\n\t\t\treturn locator{}, false', '\t\tif !ok || (false && !m.isBase(base)) {\n\t\t\treturn locator{}, false')],
 "CH24-fallback-without-note": [('query/matchchain.go', '\t\tm.note(Note{Kind: NoteVersionFallback, Key: key, Type: loc.typ, ID: loc.id, Version: version})\n\t}\n\tr := found.Resource\n\tself :=', '\t\t_ = key\n\t}\n\tr := found.Resource\n\tself :=')],
 "CH25-no-resources-is-false": [('query/matchchain.go', '\t\treturn target{}, false, fmt.Errorf("%w: %s/%s", ErrNoResources, loc.typ, loc.id)', '\t\treturn target{}, false, nil')],
 "CH26-no-identity-is-false": [('query/matchchain.go', '\t\treturn false, fmt.Errorf("%w: %s", ErrNoIdentity, f.Key)', '\t\treturn false, nil')],
 "CH27-indeterminate-chain-is-false": [('query/matchchain.go', '\tif incomplete != nil {\n\t\treturn false, incomplete\n\t}', '\tif incomplete != nil {\n\t\treturn false, nil\n\t}')],
 "CH28-contained-path-needs-resources": [('query/matchchain.go', '\tif e.Kind == searchindex.KindContained {\n\t\treturn m.followContained(e)\n\t}', '\tif m.cfg.resources == nil {\n\t\treturn target{}, false, fmt.Errorf("%w: contained", ErrNoResources)\n\t}\n\tif e.Kind == searchindex.KindContained {\n\t\treturn m.followContained(e)\n\t}')],
 "CH29-has-on-a-contained-uses-referencing": [('query/matchchain.go', '\tif m.self != nil && m.self.contained {\n\t\treturn m.hasInContainer(f)\n\t}', '\tif false && m.self != nil && m.self.contained {\n\t\treturn m.hasInContainer(f)\n\t}')],
 "CH30-reference-with-fragment-followed": [('reference.go', 'strings.ContainsAny(ref, "?#")', 'strings.ContainsAny(ref, "?")')],

 # Correcciones del code review de la 011a, ronda 1 (plan 011, §6.8).
 "CH32-compartment-row-with-a-modifier-accepted": [('query/compartment.go', '\t\tif hasLeafModifier(*f) {', '\t\tif false && hasLeafModifier(*f) {')],
 "CH33-compartment-compares-the-version": [('query/match.go', '\treturn m.current || (m.rules.unversionedMatchesVersioned && qRelative)', '\treturn m.rules.unversionedMatchesVersioned && qRelative')],
 "CH34-compartment-owner-must-exist": [('query/matchchain.go', 'func (m *matcher) compartment(c *Compartment) (bool, error) {\n\tif m.self == nil {', 'func (m *matcher) compartment(c *Compartment) (bool, error) {\n\tif m.cfg.resources != nil {\n\t\tif f, err := m.cfg.resources.Get(m.cfg.ctx, c.Def.Code, c.ID, ""); err == nil && !f.Exists {\n\t\t\treturn false, nil\n\t\t}\n\t}\n\tif m.self == nil {')],
 "CH35-implicit-root-never": [('query/compartment.go', '\troot := matchRulesByFamily[p.fam].implicitRoot && p.rt == def.Code', '\troot := false && matchRulesByFamily[p.fam].implicitRoot && p.rt == def.Code')],
 "CH36-implicit-root-in-r4": [('query/matchrules.go', '\tfamilyR4: {notNegatesSet: true, linkedPatients: true},', '\tfamilyR4: {notNegatesSet: true, linkedPatients: true, implicitRoot: true},')],
 "CH37-contained-does-not-see-its-siblings": [('extractor.go', 'opts, probe := x.evalOptions(&containedResolver{container: resourceType, containerID: containerID, contained: containedTypes})', 'opts, probe := x.evalOptions(nil)\n\t_ = containerID\n\t_ = containedTypes')],
 "CH38-contained-hash-is-not-the-container": [('extractor.go', '\ttyp, id := r.container, r.containerID\n', '\ttyp, id := "", ""\n')],
 "CH39-canonical-fragment-not-followed": [('query/matchchain.go', 'if frag, ok := canonicalContained(e); ok {', 'if frag, ok := canonicalContained(e); ok && false {')],
 "CH40-escaped-contained-key-not-read": [('extractor.go', 'if !bytes.Contains(resource, containedKey) && !bytes.Contains(resource, jsonEscape) {', 'if !bytes.Contains(resource, containedKey) {')],
 "CH41-has-in-a-contained-skips-itself": [('query/matchchain.go', '\t\tif ce.Type == h.ResourceType {\n\t\t\tids = append(ids, id)', '\t\tif ce.Type == h.ResourceType && id != m.self.id {\n\t\t\tids = append(ids, id)')],
 "CH42-identity-without-id-is-an-identity": [('query/matchchain.go', '\t\tif resourceType == "" || id == "" {', '\t\tif false {')],
 "CH43-referencing-ignores-the-target-id-between-types": [('query/resources.go', 'ok && l.frag == "" && l.typ == targetType && l.id == targetID {', 'ok && l.frag == "" && l.typ == targetType && (resourceType != targetType || l.id == targetID) {')],
 "CH44-no-hop-into-a-contained": [('query/matchchain.go', '\tif e.Kind == searchindex.KindContained {\n\t\treturn m.followContained(e)\n\t}\n\tif frag', '\tif e.Kind == searchindex.KindContained {\n\t\treturn target{}, false, nil\n\t}\n\tif frag')],
 "CH45-parse-reads-the-parameters-of-a-type-each-time": [('query/parse.go', '\tsps, ok := p.spCache[rt]\n\tif !ok {', '\tsps, ok := p.spCache[rt]\n\tif !ok || true {')],
 "CH46-chain-with-an-empty-type-accepted": [('query/chain.go', '\tif hasMod && typ == "" {', '\tif hasMod && typ == "" && false {')],
 "CH47-contained-hash-loses-the-container-id": [('extractor.go', '\ttyp, id := r.container, r.containerID\n', '\ttyp, id := r.container, ""\n')],
 "CH48-has-in-container-ignores-canonical-fragment": [('query/matchchain.go', '\t\t\t\tcanonicalContainedIs(e, m.self.id)) {', '\t\t\t\tfalse) {')],
 "CH49-compartment-row-parses-the-values-of-pruned-branches": [('query/parse.go', '\tif p.reach != "" && !(sp.Type == tReference && slices.Contains(sp.Targets, p.reach)) {', '\tif false {')],
 "CH50-parse-leaves-share-their-slices": [('query/parse.go', '\t\t\treturn ownedSP(sp), true', '\t\t\treturn sp, true')],
 "CH51-compartment-row-empty-trailing-modifier": [('query/compartment.go', 'strings.HasSuffix(seg, ":") })', 'false && strings.HasSuffix(seg, ":") })')],
 "CH52-oracle-without-implicit-root": [('chain_oracle_test.go', 'implicitRoot := w.v.name == "R5" && n.typ == x.typ && n.id == x.id', 'implicitRoot := false')],
 "CH55-contained-fragment-id-ignored": [('query/matchchain.go', '\tce, ok := c.res.Contained[e.ID]\n', '\tvar ce searchindex.ContainedResource\n\tvar first string\n\tok := false\n\tfor id, x := range c.res.Contained {\n\t\tif !ok || id < first {\n\t\t\tfirst, ce, ok = id, x, true\n\t\t}\n\t}\n')],
 "CH54-oracle-embeds-nested-contained": [('chain_oracle_test.go', '\tif hasContained(o.in.raw) || hasContained(tg.in.raw) {', '\tif hasContained(o.in.raw) {')],
 "CH56-compartment-subchain-without-reach-rejects-row": [('query/chain.go', '\tif len(targets) == 0 && p.reach != "" {', '\tif false {')],
 "CH57-container-ref-has-no-identity": [('query/match.go', '\tif e.Kind == searchindex.KindContained && e.ID == "" {\n\t\tc := m.container', '\tif false {\n\t\tc := m.container')],
 "CH58-parse-keeps-the-callers-map": [('query/compartment.go', '\tdef.Params = make(map[string][]string, len(req.def.Params))', '\tdef.Params = req.def.Params')],
})

# Plan 011b, fase A (ADR-013): versión de canonical (CV) y near (NE). Las detectan TestSpecCanonical*, TestSpecNear*, TestSpecExtractCoordinatesRange y TestControlParameters*.
muts.update({
 "CV1-fragment-stays-in-the-version": [("reference.go", 'if v, f := cutFragment(versionPart); f != "" {', 'if v, f := versionPart, ""; f != "" {')],
 "CV2-old-index-fragment-in-version-unread": [("reference.go", 'if v, f := cutFragment(version); f != "" {', 'if v, f := version, ""; f != "" {')],
 "CV3-partial-version-up-to-three-segments": [("queryrules.go", 'if len(segs) > 2 {', 'if len(segs) > 3 {')],
 "CV4-partial-version-without-the-dot": [("queryrules.go", 'strings.HasPrefix(stored, query+".")', 'strings.HasPrefix(stored, query)')],
 "CV5-partial-version-accepts-non-digits": [("queryrules.go", "if s[i] < '0' || s[i] > '9' {", 'if false {')],
 "CV6-r5-version-is-exact": [("query/matchrules.go", 'familyR5: {qualifiedContained: true, partialCanonicalVersion: true, ', 'familyR5: {qualifiedContained: true, ')],
 "CV7-url-version-ignored": [("query/match.go", 'return v.CanonicalVersion == nil || m.hasVersion(f, *v.CanonicalVersion), nil', 'return true, nil')],
 "CV8-below-version-ignored": [("query/match.go", '(qv == "" || searchindex.CanonicalVersionCovers(qv, ev))', '(qv == "" || len(ev) >= 0)')],
 "CV9-r5-above-canonical-accepted": [("query/parse.go", 'case mod == modAbove && matchRulesByFamily[p.fam].aboveCanonicalNeedsScheme && rv.Reference.Kind == searchindex.KindCanonical:', 'case mod == modAbove && matchRulesByFamily[p.fam].aboveCanonicalNeedsScheme && rv.Reference.Kind == searchindex.KindCanonical && false:')],
 "CV10-canonical-fragment-ignored-in-match": [("query/match.go", 'return eu == qu && ef == qf && m.sameVersion(qv, ev)', '_ = ef\n\t\treturn eu == qu && m.sameVersion(qv, ev)')],
 "CV11-abstract-types-are-canonical": [("definitions/canonical.go", 'd.Kind == "resource" && !d.Abstract && ', 'd.Kind == "resource" && ')],
 "CV12-r4-list-for-r4b": [("queryrules.go", '{"4.3.", []string{', '{"4.9.", []string{')],
 "CV13-fragment-only-canonical-has-a-url": [("reference.go", 'url, fragment = cutFragment(urlPart)\n\treturn url, "", fragment', 'return urlPart, "", ""')],
 "NE2-zero-radius-uses-the-tolerance": [("query/near.go", 'if v.Radius == 0 {\n\t\treturn samePoint', 'if v.Radius < 0 {\n\t\treturn samePoint')],
 "NE3-no-tolerance": [("query/near.go", 'd <= v.Radius+nearToleranceMeters', 'd <= v.Radius')],
 "NE4-earth-radius-rounded": [("query/near.go", 'earthRadiusMeters = 6371008.8', 'earthRadiusMeters = 6371000.0')],
 "NE5-poles-need-the-same-longitude": [("query/near.go", 'if a.Latitude.Abs().Equal(decimal.NewFromInt(90)) {', 'if false {')],
 "NE6-antimeridian-is-two-points": [("query/near.go", 'return a.Longitude.Abs().Equal(decimal.NewFromInt(180)) && b.Longitude.Abs().Equal(decimal.NewFromInt(180))', 'return false')],
 "NE7-out-of-range-positions-match": [("query/near.go", 'if !searchindex.ValidCoordinates(c.Latitude, c.Longitude) {\n\t\t\tm.note(', 'if false {\n\t\t\tm.note(')],
 "NE8-default-unit-is-meters": [("query/near.go", 'defaultNearUnit = "km"', 'defaultNearUnit = "m"')],
 "NE9-negative-distance-accepted": [("query/near.go", 'if dist.IsNegative() {', 'if false {')],
 "NE10-latitude-and-longitude-swapped": [("query/near.go", 'lat, err := nearCoordinate(parts[0], "latitude")', 'lat, err := nearCoordinate(parts[1], "latitude")'), ("query/near.go", 'lon, err := nearCoordinate(parts[1], "longitude")', 'lon, err := nearCoordinate(parts[0], "longitude")')],
 "NE11-near-distance-is-the-farthest": [("query/near.go", 'if !ok || d < meters {', 'if !ok || d > meters {')],
 "NE12-extract-does-not-warn-out-of-range": [("adr001.go", 'if !ValidCoordinates(lat, lon) {\n\t\t// El valor', 'if false {\n\t\t// El valor')],
 "NE13-default-distance-altered": [("query/near.go", 'nv.Radius, nv.Defaulted = p.cfg.nearDefault, true', 'nv.Radius, nv.Defaulted = p.cfg.nearDefault*2, true')],
 "NE14-non-length-units-accepted": [("query/near.go", 'if !ok || c.Code != nearLengthUnit {', 'if !ok {')],
 "NE15-zero-default-distance-accepted": [("query/near.go", 'if p.cfg.nearDefault <= 0 || math.IsNaN', 'if p.cfg.nearDefault < 0 || math.IsNaN')],
 "R1a-wildcard-types-hardcoded": [("query/include.go", 'for _, t := range prov.ResourceTypes() {', 'for _, t := range prov.ResourceTypes()[:2] {')],
 "R1a2-abstract-types-are-resource-types": [("definitions/fromcontext.go", 'd.ResourceTypes = c.ResourceTypes()\n', 'd.ResourceTypes = slices.Concat(c.ResourceTypes(), c.AbstractResourceTypes())\n')],
 "R1b-canonical-candidates-not-filtered-by-type": [("query/include.go", 'if !slices.Contains(c.Types, r.Type) {', 'if false {')],
 "R1b2-canonical-targets-ignore-the-parameter": [("query/include.go", 'if len(sp.Targets) > 0 && !slices.Contains(sp.Targets, t) || s.Target != "" && t != s.Target {', 'if s.Target != "" && t != s.Target {')],
 "R1b3-memory-by-canonical-ignores-types": [("query/resources.go", 'if len(types) == 0 || slices.Contains(types, t) {', 'if len(types) == 0 || slices.Contains(types, t) || true {')],
 "R1b4-reverse-canonical-of-a-non-canonical-type": [("query/include.go", 'canonical := url != "" && hasCanonical && slices.Contains(s.CanonicalTypes, r.Type)', 'canonical := url != "" && hasCanonical')],
 "R1c-near-arc-by-law-of-cosines": [("query/near.go", 'return earthRadiusMeters * math.Atan2(y, x)', 'return earthRadiusMeters*math.Acos(math.Max(-1, math.Min(1, x))) + 0*y')],
 "R1d-sort-canonical-text-reads-the-raw-url": [("query/sort.go", 'url, version, fragment := e.CanonicalParts()\n\t\tif version != "" {', 'url, version, fragment := e.URL, "", ""\n\t\tif version != "" {')],
 "R1f-near-distance-of-the-first-filter": [("query/near.go", '\t\t\t\t}\n\t\t\t}\n\t\t}\n\t}\n\treturn meters, ok\n}', '\t\t\t\t}\n\t\t\t}\n\t\t}\n\t\treturn meters, ok\n\t}\n\treturn meters, ok\n}')],
 "R1g-set-claims-to-have-read-the-hierarchies": [("definitions/hierarchy.go", 'func (s *Set) HierarchiesRead() bool { return s.hierarchiesRead }', 'func (s *Set) HierarchiesRead() bool { return true }')],
 "R1g2-parse-ignores-that-hierarchies-were-not-read": [("query/hierarchy.go", 'if !ok || !prov.HierarchiesRead() {', 'if !ok {')],
 "R1h-above-canonical-by-family-in-code": [("query/parse.go", 'case mod == modAbove && matchRulesByFamily[p.fam].aboveCanonicalNeedsScheme && rv.Reference.Kind == searchindex.KindCanonical:', 'case mod == modAbove && p.fam == familyR5 && rv.Reference.Kind == searchindex.KindCanonical:')],
})

# Plan 011b, code review ronda 2 (§6.12): R2a a R2g.
muts.update({
 "R2a-fragment-canonical-container-limited-to-targets": [("query/include.go", 'Types: s.CanonicalTypes},\n', 'Types: s.canonicalTargets(sp)},\n')],
 "R2a2-fragment-canonical-without-the-child-check": [("query/include.go", 'if ch, ok := r.Result.Contained[c.frag]; !ok || len(c.child) > 0 && !slices.Contains(c.child, ch.Type) {', 'if _, ok := r.Result.Contained[c.frag]; false && !ok {')],
 "R2a3-fragment-canonical-child-of-any-type": [("query/include.go", '!ok || len(c.child) > 0 && !slices.Contains(c.child, ch.Type) {', '!ok || len(c.child) > 0 && false && ch.Type == "" {')],
 "R2b-hierarchy-ignores-the-entry-version": [("query/hierarchy.go", 'if versioned && version != "" {', 'if false {')],
 "R2b2-hierarchy-root-matches-any-version": [("query/hierarchy.go", 's.pinned[k+"/"+version] = true', 's.pinned[k+"/"] = true')],
 "R2d-below-local-absolute-url-needs-no-hierarchy": [("query/parse.go", 'case mod == modBelow && p.isLocalAbsolute(rv.Reference):', 'case false:')],
 "R2e-id-only-value-matches-a-non-hierarchy-type": [("query/hierarchy.go", 'if !isHierarchyType(etyp) {', 'if false {')],
 "R2f-hierarchy-does-not-resolve-contained-entries": [("query/hierarchy.go", "if e.Kind == searchindex.KindContained && e.ID != \"\" {\n\t\t// Un contenido no tiene", "if false {\n\t\t// Un contenido no tiene")],
 "R2g-include-from-contained-skips-the-container-reference": [("query/include.go", 'if c := r.Contained; e.ID == "" && c != nil', 'if c := r.Contained; false && c != nil')],
})

# Plan 011b, code review ronda 3 (§6.14): R3a a R3c.
muts.update({
 "R3a-revinclude-fragment-without-the-container-check": [("query/include.go", 'if ch, ok := c.target.Result.Contained[f]; ok && (len(c.child) == 0 || slices.Contains(c.child, ch.Type)) {', 'if true {')],
 "R3a2-revinclude-fragment-child-of-any-type": [("query/include.go", 'if ch, ok := c.target.Result.Contained[f]; ok && (len(c.child) == 0 || slices.Contains(c.child, ch.Type)) {', 'if _, ok := c.target.Result.Contained[f]; ok {')],
 "R3a3-memory-edges-lose-the-fragment": [("query/resources.go", 'Edge{From: cur, Version: ev, Fragment: frag}', 'Edge{From: cur, Version: ev, Fragment: frag[:0]}')],
 "R3c-urn-query-keeps-its-fragment": [("query/match.go", 'case q.Kind == searchindex.KindURN:', 'case false:')],
})

# Plan 011b, fase B (ADR-013): _sort (SO). Las detectan TestSpecSort*, FuzzParseSort y TestSortOracle.
muts.update({
 "SO1-repeated-sort-replaces-the-first": [("query/sort.go", "\tq.Sort = append(q.Sort, keys...)", "\tq.Sort = keys")],
 "SO2-descending-takes-the-minimum": [("query/sort.go", "(!k.Desc && d < 0) || (k.Desc && d > 0)", "(!k.Desc && d < 0) || (k.Desc && d < 0)")],
 "SO3-missing-first-when-descending": [("query/sort.go", "if ka.Desc && ca.Kind != ColumnMissing {", "if ka.Desc {")],
 "SO4-date-descending-uses-the-start": [("query/sort.go", "\tif desc {\n\t\tif e.OpenEnd {", "\tif false {\n\t\tif e.OpenEnd {")],
 "SO5-open-end-is-not-infinite": [("query/sort.go", "\t\t\treturn infTime(1)\n", "\t\t\treturn timeCol(e.End)\n")],
 "SO6-no-id-tiebreak": [("query/sort.go", "\tif c := strings.Compare(a.ID, b.ID); c != 0 {", "\tif c := 0; c != 0 {")],
 "SO7-no-type-tiebreak": [("query/sort.go", "if c := strings.Compare(a.Type, b.Type); c != 0 {", "if c := strings.Compare(a.Type, b.Type); c != 0 && false {")],
 "SO8-delegated-key-ends-the-comparison": [("query/sort.go", "\t\tif ka.Delegated || kb.Delegated {\n\t\t\tcontinue\n", "\t\tif ka.Delegated || kb.Delegated {\n\t\t\treturn strings.Compare(a.ID, b.ID)\n")],
 "SO9-text-modifier-in-r4": [("queryrules.go", '{"4.0.", versionRules{exponentShift: true}},', '{"4.0.", versionRules{exponentShift: true, sortText: true}},')],
 "SO10-score-loses-its-position": [("query/sort.go", "\t\t\tk.Delegated = true\n\t\t\tkeys = append(keys, k)\n", "\t\t\tk.Delegated = true\n")],
 "SO11-near-sort-without-near-accepted": [("query/sort.go", "\tif hasNearFilter(*q) {\n\t\treturn\n\t}", "\tif true {\n\t\treturn\n\t}")],
 "SO12-quantity-ignores-the-canonical-form": [("query/sort.go", "\tif e.Canonical != nil {\n\t\treturn e.Canonical.Code", "\tif e.Canonical != nil && false {\n\t\treturn e.Canonical.Code")],
 "SO13-string-sorts-by-its-original-text": [("query/sort.go", "cands = append(cands, []Column{textCol(e.Normalized)})", "cands = append(cands, []Column{textCol(e.Exact)})")],
 "SO14-ascending-range-uses-the-high-bound": [("query/sort.go", "bound, other, inf := e.Low, e.High, -1", "bound, other, inf := e.High, e.Low, 1")],
 "SO15-open-range-bound-has-no-unit": [("query/sort.go", "unit, _ = quantityUnitValue(*other)", "_, _ = quantityUnitValue(*other)")],
 "SO16-near-sorts-by-the-negated-distance": [("query/sort.go", "numCol(decimal.NewFromFloat(d))", "numCol(decimal.NewFromFloat(-d))")],
 "SO17-multiple-values-use-the-first": [("query/sort.go", "for _, c := range cands[1:] {", "for _, c := range cands[1:1] {")],
 "SO18-token-text-ignores-the-concept-text": [("query/sort.go", "firstText(e.Display, e.Text)", "e.Display")],
 "SO19-reference-sorts-by-its-url": [("query/sort.go", "\tcase e.Type != \"\" && e.ID != \"\":\n\t\treturn e.Type", "\tcase false:\n\t\treturn e.Type")],
 "SO20-unknown-sort-key-keeps-its-own-key": [("query/sort.go", "unk.Key = prm.Key", "unk.Key = raw")],
 "SO22-open-start-is-not-infinite": [("query/sort.go", "\tif e.OpenStart {\n\t\treturn infTime(-1)\n\t}", "\tif e.OpenStart {\n\t\treturn timeCol(e.Start)\n\t}")],
 "SO23-oracle-ignores-the-width-of-intervals": [("sort_oracle_test.go", "scal = slices.DeleteFunc(scal, func(it *sortItem) bool { return colsString(it.scalarKey[len(it.scalarKey)-1:]) != best })", "_ = best")],
})

# Plan 011b, fase C1 (ADR-013): IN (_include y _revinclude) y HI (jerarquías).
muts.update({
 "IN1-any-include-modifier-is-accepted": [("query/include.go", "if mod != modIterate {", "if false {")],
 "IN2-first-level-directives-iterate": [("query/include.go", "if level == 0 || s.Iterate {", "if true {")],
 "IN3-one-iteration-too-many": [("query/include.go", "if level > iterations {", "if level > iterations+1 {")],
 "IN4-resource-cap-is-off-by-one": [("query/include.go", "len(next) > room {", "len(next) > room+1 {")],
 "IN5-already-seen-resources-are-included-again": [("query/include.go", "if !isSeen(c) {", "if !isSeen(c) || true {")],
 "IN6-match-without-version-does-not-cover-its-versions": [("query/include.go", "return seen[keyOf(r)] || noVersion[[2]string{r.Type, r.ID}]", "return seen[keyOf(r)]")],
 "IN7-target-not-declared-by-the-parameter-is-accepted": [("query/include.go", "if spec.Target != \"\" && len(sp.Targets) > 0 && !slices.Contains(sp.Targets, spec.Target) {", "if false {")],
 "IN8-canonical-partial-version-flag-is-inverted": [("query/include.go", "canonReq{CanonicalRequest: CanonicalRequest{URL: url, Version: version, Partial: partial, Types: types}}", "canonReq{CanonicalRequest: CanonicalRequest{URL: url, Version: version, Partial: !partial, Types: types}}")],
 "IN9-revinclude-ignores-the-named-version": [("query/include.go", "if e.Version != \"\" && r.ver != \"\" && e.Version != r.ver {", "if false {")],
 "IN10-bare-wildcard-is-valid-in-every-version": [("query/include.go", "parts[0] != includeWildcard || !matchRulesByFamily[p.fam].includeWildcard", "parts[0] != includeWildcard")],
 "IN11-forward-target-filter-is-ignored": [("query/include.go", "if s.Target != \"\" && loc.typ != s.Target {\n\t\t\t\t\t\t\tcontinue\n\t\t\t\t\t\t}\n\t\t\t\t\t\tg.gets", "if false {\n\t\t\t\t\t\t\tcontinue\n\t\t\t\t\t\t}\n\t\t\t\t\t\tg.gets")],
 "IN12-source-must-be-the-searched-type-is-not-checked": [("query/include.go", "if !spec.Rev && spec.Source != \"\" && spec.Source != searched {", "if false {")],
 "IN13-included-level-is-not-sorted": [("query/include.go", "slices.SortFunc(out, compareIdentified)\n\treturn out, nil\n}\n\n// runGroup", "\treturn out, nil\n}\n\n// runGroup")],
 "IN14-revinclude-ignores-the-declared-targets": [("query/include.go", "direct := (len(sp.Targets) == 0 || slices.Contains(sp.Targets, r.Type)) && (s.Target", "direct := (s.Target")],
 "IN15-oracle-ignores-the-canonical-version": [("include_oracle_test.go", "if c.version == \"\" || v != \"\" && canonCovers(r5, c.version, v) {\n\t\t\t\twant = append", "if true {\n\t\t\t\twant = append")],
 "HI2-climb-does-not-detect-server-cycles": [("query/hierarchy.go", "if visited[n] {\n\t\t\t\tcontinue\n\t\t\t}\n\t\t\tvisited[n] = true\n\t\t\texpand(res, sc, false)", "visited[n] = true\n\t\t\texpand(res, sc, false)")],
 "HI3-exact-match-does-not-count": [("query/hierarchy.go", "if m.sameResource(ql, qRelative, el, \"\") {\n\t\treturn true, nil", "if false && m.sameResource(ql, qRelative, el, \"\") {\n\t\treturn true, nil")],
 "HI4-climb-ignores-the-cap": [("query/hierarchy.go", "if level > iterations || len(asked)-1 > maxNodes {", "if false {")],
 "HI5-climb-follows-other-types": [("query/hierarchy.go", "if loc.typ != h.ResourceType {\n\t\t\t\t\t\tcontinue\n\t\t\t\t\t}\n\t\t\t\t\tnext = append(next, hop{typ: loc.typ, id: loc.id, version: loc.version})", "if false {\n\t\t\t\t\t\tcontinue\n\t\t\t\t\t}\n\t\t\t\t\tnext = append(next, hop{typ: loc.typ, id: loc.id, version: loc.version})")],
 "HI7-target-without-hierarchy-is-accepted": [("query/hierarchy.go", "if len(out) == 0 {\n\t\treturn nil, fmt.Errorf(\"%w: no target", "if false {\n\t\treturn nil, fmt.Errorf(\"%w: no target")],
 "HI8-hierarchy-marker-false-counts": [("definitions/hierarchy.go", "x.ValueBoolean != nil && *x.ValueBoolean", "x.ValueBoolean != nil")],
 "HI9-hierarchy-needs-no-self-target": [("definitions/hierarchy.go", "t.Code != \"Reference\" || !slices.Contains(t.TargetProfile, sd.URL)", "t.Code != \"Reference\"")],
 "CT1-old-result-is-not-indeterminate": [("query/contained.go", "if !r.ContainedByPosition {\n\t\treturn nil, fmt.Errorf", "if false {\n\t\treturn nil, fmt.Errorf")],
 "CT2-match-returns-normal-resources-with-contained-true": [("query/match.go", "if q.Contained == ContainedTrue {", "if false {")],
 "CT3-false-also-searches-contained": [("query/contained.go", "if q.Contained != ContainedTrue && q.Contained != ContainedBoth {", "if false {")],
 "CT4-both-does-not-search-contained": [("query/contained.go", "if q.Contained != ContainedTrue && q.Contained != ContainedBoth {", "if q.Contained != ContainedTrue {")],
 "CT5-container-version-is-dropped": [("query/contained.go", "ContainerVersion: m.cfg.identVersion}", "ContainerVersion: \"\"}")],
 "CT6-contained-without-id-are-not-judged": [("query/contained.go", "for pos, cr := range r.ContainedAt {\n\t\tif cr.Type == q.ResourceType {", "for pos, cr := range r.ContainedAt {\n\t\tif false && cr.Type == q.ResourceType {")],
 "CT7-contained-resource-is-the-compartment-root": [("query/matchchain.go", "if c.Self && !m.self.contained && m.self.typ", "if c.Self && m.self.typ")],
 "CT8-has-ignores-siblings-without-id": [("query/matchchain.go", "for pos, ce := range c.res.ContainedAt {\n\t\tif ce.Type == h.ResourceType {", "for pos, ce := range c.res.ContainedAt {\n\t\tif false && ce.Type == h.ResourceType {")],
 "CT9-contained-without-id-is-referred-by-the-container": [("query/matchchain.go", "if m.self.id != \"\" && (e.Kind", "if (e.Kind")],
 "CT11-extract-drops-contained-without-id": [("extractor.go", "found = append(found, item{obj.Data(), \"\", typ, pos})", "_ = pos")],
 "CT12-extract-does-not-mark-by-position": [("extractor.go", "res.ContainedByPosition = true", "")],
 "CT14-revinclude-leaves-a-contained-resource": [("query/include.go", "if s.Rev && r.Contained != nil {", "if false {")],
 "CT15-sort-ignores-the-container": [("query/sort.go", "return compareContainedRef(a.Contained, b.Contained)", "return 0")],
 "CT16-container-type-is-the-searched-type": [("query/contained.go", "ctr := &container{typ: m.cfg.ident.typ,", "ctr := &container{typ: q.ResourceType,")],
 "CT17-has-on-an-old-result-is-a-false": [("query/matchchain.go", "if !c.res.ContainedByPosition {\n\t\t// Un contenido sin id, que un Result anterior", "if false {\n\t\t// Un contenido sin id, que un Result anterior")],
 "CT18-oracle-shares-id-queries-with-the-child-without-id": [("chain_oracle_test.go", "return variant.id == \"\" && strings.HasPrefix(gq.params[0].Key, \"_id\")", "return false")],
 "CT19-precision-is-not-read-back": [("index.go", "*p = Precision(i)", "*p = Precision(i - i)")],
 "CT20-contained-ref-ignores-the-container-id": [("query/contained.go", "ref := ContainedRef{ContainerType: ctr.typ, ContainerID: ctr.self.id,", "ref := ContainedRef{ContainerType: ctr.typ,")],
})

# Plan 012, fase 1 (ADR-014): HU (la subida de las jerarquías).
muts.update({
 "HU1-edge-drops-the-version-it-names": [("query/hierarchy.go", "next = append(next, hop{typ: loc.typ, id: loc.id, version: loc.version})", "next = append(next, hop{typ: loc.typ, id: loc.id})")],
 "HU2-contained-visited-ignores-its-container": [("query/hierarchy.go", "n := sc.key + \"#\" + hp.cid", "n := \"#\" + hp.cid")],
 "HU3-contained-dedupe-ignores-its-container": [("query/hierarchy.go", "return \"1|\" + h.scope.key + \"|\" + h.cid", "return \"1||\" + h.cid")],
 "HU4-contained-cycles-are-not-detected": [("query/hierarchy.go", "if visited[n] {\n\t\t\t\t\tcontinue\n\t\t\t\t}\n\t\t\t\tvisited[n] = true\n\t\t\t\texpand(searchindex.Result{Index: ce.Index", "visited[n] = true\n\t\t\t\texpand(searchindex.Result{Index: ce.Index")],
 "HU5-hierarchy-parameters-are-mixed": [("query/hierarchy.go", "for _, e := range res.Index.References[h.Param] {", "for _, e := range mixedRefs(res.Index.References) {"), ("query/hierarchy.go", "func sortHops(hs []hop) {", "func mixedRefs(m map[string][]searchindex.Reference) []searchindex.Reference {\n\tvar out []searchindex.Reference\n\tfor _, v := range m {\n\t\tout = append(out, v...)\n\t}\n\treturn out\n}\n\nfunc sortHops(hs []hop) {")],
 "HU6-a-missing-resource-is-a-false": [("query/hierarchy.go", "incompletef(\"%s/%s does not exist, so what is above it is unknown\", hp.typ, hp.id)", "_ = hp")],
 "HU7-root-fallback-reads-the-current-version": [("query/hierarchy.go", "if hp.root {\n\t\t\t\t\tset.add(hp.typ, hp.id, hp.version, hp.frag)\n\t\t\t\t\tincompletef(\"version", "if false && hp.root {\n\t\t\t\t\tset.add(hp.typ, hp.id, hp.version, hp.frag)\n\t\t\t\t\tincompletef(\"version")],
 "HU8-incomplete-parameter-is-ignored": [("query/hierarchy.go", "if err := sub.complete(h.Param); err != nil {\n\t\t\t\tincompletef(", "if err := sub.complete(h.Param); err != nil && false {\n\t\t\t\tincompletef(")],
 "HU9-versioned-lookup-ignores-the-pinned-version": [("query/hierarchy.go", "if versioned && version != \"\" {\n\t\treturn s.pinned", "if false {\n\t\treturn s.pinned")],
 "HU10-contained-resources-are-members": [("query/hierarchy.go", "visited[n] = true\n\t\t\t\texpand(searchindex.Result{Index: ce.Index", "visited[n] = true\n\t\t\t\tset.add(ce.Type, hp.cid, \"\", \"\")\n\t\t\t\texpand(searchindex.Result{Index: ce.Index")],
 "HU11-reads-are-not-memoized": [("query/hierarchy.go", "if _, ok := memo.gets[r]; ok || asked[r] {", "if _, ok := memo.gets[r]; ok && false || asked[r] {")],
 "HU12-missing-version-is-followed-with-a-versioned-query": [("query/hierarchy.go", "if versioned && hp.version != \"\" && hp.frag == \"\" {\n\t\t\t\t\tcontinue\n\t\t\t\t}\n\t\t\t\tif hp.frag", "if hp.frag")],
 "HU13-dangling-named-version-is-a-member": [("query/hierarchy.go", "if !hp.root && versioned && hp.version != \"\" && hp.frag == \"\" {\n\t\t\t\t\tcontinue", "if false {\n\t\t\t\t\tcontinue")],
 "HU14-unindexed-contained-is-not-indeterminate": [("query/hierarchy.go", "if !sc.res.ContainedIndexed {\n\t\t\t\t\tincompletef(", "if false {\n\t\t\t\t\tincompletef(")],
 "HU15-contained-edge-to-the-container-is-dropped": [("query/hierarchy.go", "if !sc.known || sc.typ != h.ResourceType {", "if true {")],
 "HU16-above-skips-the-contained-membership-rule": [("query/hierarchy.go", "if f.Modifier != modBelow {\n\t\t\treturn false, nil\n\t\t}\n\t\treturn m.hierarchicalContained", "return m.hierarchicalContained")],
 "HU17-unversioned-entry-is-pinned-to-no-version": [("query/hierarchy.go", "set.add(hp.typ, hp.id, pinned, \"\")", "set.add(hp.typ, hp.id, pinned[:0], \"\")")],
 "HU18-memo-ignores-whether-the-query-is-versioned": [("query/hierarchy.go", "key := climbKey{h.ResourceType, h.Param, start.id, start.version, start.frag, start.typ, start.root, versioned}", "key := climbKey{h.ResourceType, h.Param, start.id, start.version, start.frag, start.typ, start.root, false}")],
})

# Plan 012, fase 2 (ADR-014, D3): FR (`Tipo/id#hijo`).
muts.update({
 "FR1-reference-drops-the-fragment": [("reference.go", "h.URL, h.Fragment = ref, frag", "h.URL = ref")],
 "FR2-same-resource-ignores-the-fragment": [("query/match.go", "q.frag != e.frag, // el destino de `Tipo/id#hijo` es el hijo, no el contenedor\n", "")],
 "FR3-r5-does-not-read-qualified-contained": [("queryrules.go", "sortText: true, qualifiedContained: true}", "sortText: true}")],
 "FR4-matcher-r5-rule-is-missing": [("query/matchrules.go", "familyR5: {qualifiedContained: true, ", "familyR5: {")],
 "FR5-qualified-reference-to-the-own-container-is-followed": [("query/matchchain.go", "return m.rules.qualifiedContained && m.self != nil", "return false && m.rules.qualifiedContained && m.self != nil")],
 "FR6-fragment-chain-ignores-the-container-version": [("query/matchchain.go", "version := loc.version\n\tif m.current {\n\t\tversion = \"\"", "version := \"\"\n\tif m.current {\n\t\tversion = \"\"")],
 "FR7-fragment-chain-judges-the-container-not-the-child": [("query/matchchain.go", "return target{typ: ce.Type, m: m.sub(searchindex.Result{Index: ce.Index, Warnings: ce.Warnings}, &identity{typ: ce.Type, id: loc.frag, contained: true}, c)}, true, nil\n}\n\n", "return target{typ: ce.Type, m: m.sub(searchindex.Result{Index: r.Result.Index, Warnings: ce.Warnings}, &identity{typ: ce.Type, id: loc.frag, contained: true}, c)}, true, nil\n}\n\n")],
 "FR8-hierarchy-child-type-ignores-reference-type": [("query/hierarchy.go", "if e.TargetType != \"\" {\n\t\treturn e.TargetType, nil", "if false {\n\t\treturn e.TargetType, nil")],
 "FR9-hierarchy-child-type-ignores-the-single-target": [("query/hierarchy.go", "if ts := f.Param.Targets; len(ts) == 1 {", "if ts := f.Param.Targets; false {")],
 "FR10-extract-does-not-store-reference-type": [("adr001.go", "r.TargetType = typ", "_ = typ")],
 "FR11-extract-hides-the-type-filter-loss": [("extractor.go", "res.warn(sp, reasonFragmentTarget)", "_ = res")],
 "FR12-sort-key-of-a-fragment-reference-is-the-container": [("query/sort.go", "case e.Fragment != \"\":", "case e.Fragment != \"\" && false:")],
 "FR13-referencing-returns-the-contained-child-referrers": [("query/resources.go", "ok && l.frag == \"\" && l.typ == targetType", "ok && l.typ == targetType")],
 "FR14-parse-keeps-a-local-absolute-fragment-as-canonical": [("query/parse.go", "if r.Kind != searchindex.KindCanonical || r.Fragment == \"\"", "if true || r.Kind != searchindex.KindCanonical || r.Fragment == \"\"")],
 "FR15-include-fragment-ignores-the-child-type": [("query/include.go", "if ch, ok := fd.Resource.Result.Contained[f.frag]; ok && (len(f.child) == 0 || slices.Contains(f.child, ch.Type)) {", "if _, ok := fd.Resource.Result.Contained[f.frag]; ok {")],
 "FR16-hierarchy-climb-ignores-reference-type-of-an-edge": [("query/hierarchy.go", "if e.TargetType != \"\" && e.TargetType != h.ResourceType {\n\t\t\t\t\t\t\tcontinue", "if false {\n\t\t\t\t\t\t\tcontinue")],
 "FR17-hierarchy-climb-ignores-the-child-type": [("query/hierarchy.go", "ce, ok := res.Contained[hp.frag]\n\t\t\t\tif !ok || ce.Type != h.ResourceType {", "ce, ok := res.Contained[hp.frag]\n\t\t\t\tif !ok {")],
 "FR18-absolute-fragment-literal-never-matches": [("query/match.go", "return withFragment(e.URL, e.Fragment) == withFragment(q.URL, q.Fragment) && (q.Version == \"\" || e.Version == q.Version)", "return e.Fragment == \"\" && e.URL == q.URL && e.Version == q.Version")],
 "FR19-hierarchy-eligibility-uses-the-container-type": [("query/hierarchy.go", "etyp := el.typ\n\tif el.frag != \"\" {", "etyp := el.typ\n\tif false {")],
 "FR20-fragment-must-be-an-id": [("reference.go", "!strings.Contains(head, \"?\") && validID(frag) {", "!strings.Contains(head, \"?\") && frag != \"\" {")],
 "FR21-hierarchy-rejects-a-fragment-value-by-its-container-type": [("query/parse.go", "rv.Reference.Fragment == \"\" && !slices.ContainsFunc", "!slices.ContainsFunc")],
 "FR22-oracle-ignores-reference-type-of-a-fragment": [("source_rules_test.go", "if rtype != \"\" && isResource(rtype) {\n\t\t\t\t\tr.TargetType = rtype", "if false {\n\t\t\t\t\tr.TargetType = rtype")],
 "FR23-include-fragment-ignores-the-container-qualified-check": [("query/include.go", "if c := r.Contained; c != nil && m.rules.qualifiedContained && loc.typ == c.ContainerType", "if c := r.Contained; c != nil && false && loc.typ == c.ContainerType")],
})

# Plan 012, fase 3 (ADR-014, D4): RV (`_revinclude` de un canonical con fragmento
# desde un contenedor de otro tipo).
muts.update({
 "RV1-parse-target-gate-is-not-relaxed-for-canonical-pages": [("query/include.go", "spec.Target != searched && !p.canonicalType(searched) {", "spec.Target != searched {")],
 "RV2-parse-target-gate-ignores-the-fragment-child": [("query/include.go", "spec.Target != searched && !frag {", "spec.Target != searched {")],
 "RV3-parse-searched-type-gate-ignores-the-fragment-child": [("query/include.go", "!slices.Contains(sp.Targets, searched) && !frag {", "!slices.Contains(sp.Targets, searched) {")],
 "RV4-page-gate-is-not-relaxed": [("query/include.go", "if !direct && !canonical {", "if !direct {")],
 "RV5-fragment-only-page-admits-plain-references": [("query/include.go", "if plain && !c.fragOnly {", "if plain {")],
 "RV6-fragment-only-flag-is-lost": [("query/include.go", "child: child, fragOnly: !direct})", "child: child})")],
 "RV7-target-is-applied-to-the-container-not-the-child": [("query/include.go", "child: child, fragOnly: !direct})", "child: child[:0], fragOnly: !direct})")],
 "RV9-empty-fragment-edge-is-admitted-without-verification": [("query/include.go", "frags, plain = canonicalEdgeFragments(e.From, c.req)", "frags, plain = nil, true")],
 "RV10-edge-verification-ignores-the-named-version-and-url": [("query/include.go", "if !canonicalVersionMatches(eu, ev, req.URL, req.Version, req.Partial) {", "if !canonicalVersionMatches(eu, ev, req.URL, req.Version, req.Partial) && false {")],
 "RV11-edge-verification-never-sees-plain-references": [("query/include.go", "if frag == \"\" {\n\t\t\tplain = true", "if frag == \"\" && false {\n\t\t\tplain = true")],
 "RV12-fragment-child-ignores-the-page-type": [("query/include.go", "if !p.canonicalType(searched) {\n\t\treturn false", "if false {\n\t\treturn false")],
 "RV13-fragment-child-target-need-not-be-canonical": [("query/include.go", "return p.canonicalType(target) && (len(sp.Targets) == 0", "return (len(sp.Targets) == 0")],
 "RV14-fragment-child-parameter-need-not-name-a-canonical": [("query/include.go", "return slices.ContainsFunc(sp.Targets, p.canonicalType)", "return true")],
 "RV15-oracle-ignores-the-version-rule-of-the-fragment-referrer": [("include_oracle_test.go", "covered := c.version == \"\" || version != \"\" && canonCovers(r5, c.version, version)", "covered := (c.version == \"\" || version != \"\" && canonCovers(r5, c.version, version)) || true")],
 "RV16-fragment-only-edge-of-unindexed-contained-is-admitted": [("query/include.go", "if !c.target.Result.ContainedIndexed {\n\t\t\t\t\t\tm.note(Note{Kind: NoteCanonicalNotResolved, Key: g.key, URL: c.req.URL", "if false {\n\t\t\t\t\t\tm.note(Note{Kind: NoteCanonicalNotResolved, Key: g.key, URL: c.req.URL")],
})

ORACLES = "TestStringAddressDateShapedElements|TestDatePrecisionIntervals|TestDateTimeWithTime|TestInstant|TestDateFormsInvalidForTheirType|TestUnparseableDates|TestDatesInTheCallZone|TestPeriod|TestStringLiteralsGuard|TestFHIRNamesOnlyInADR001|TestTiming|TestDateOnStringIsUnsupported|TestDateOnAgeIsUnsupported|TestDateMetamorphicEquivalentForms|TestDateMetamorphicZoneShift|TestDateParamTypesCovered|TestNoDateValueDropped|TestDateFormsMatchRegex|TestOracleDate|TestOracleExpectedDate|TestOracleDateReasons|TestNumber|TestQuantity|TestCanonical|TestNonAffineSpecialUnitsHaveNoCanonical|TestBindingSystem|TestBounds|TestCanonicalOfDefinitionsFollowsEssence|TestCanonicalizerIsConcurrent|TestComposite|TestNear|TestSpecialNotImplemented|TestCompositionRelation|TestUnionEquality|TestCompositeOracleSeesSharedNavigation|TestLocationsUnder|TestSearchParameterByCanonical|TestAllSearchParameters|TestUnknownParamTypesAreReported|TestDateFormSubstitution|TestHL7DateForms|TestLocalDayBounds|TestLocalDaysCoverTheirDate|TestLocalDayBoundsMatchBruteForce|TestZoneBoundsDefect|TestZoneBoundsDefectEdges|TestLocalDaysBounds|TestNextCalendarDay|TestZoneDataDefectIsReported|TestFhirpathInvalidFormsKnownLoss|TestSilentDateDropsSeesIdenticalValues|TestElementTypes|TestSubtypesAndValuelessRows|TestTokenIdentifier|TestProfiledTypesFollowTheirProfile|TestProfileForVersioned|TestDeriveAttachmentWithoutData|TestTypeSDVersionedProfile|TestNoProfileOnSpecialBuilders|TestAttachmentDigest|TestAttachmentSizeAndHashFromData|TestNoProfileOrAttachmentErrors|TestContainedOnlyWhereDefined|TestExcludeOfAPartialValueSet|TestBindingVersionFallbackIsRecorded|TestUnsourcedRecoversEveryCodedChoice|TestExcludeOfAnotherVersionIsNoCycle|TestFallbackOfANonWinningVersionIsRecorded|TestTypeOf|TestTypeOfMatchesGeneratedLeaves|TestCachePathFollowsAMovedCheckout|TestReadVerdictsAcceptsExplainedNoVerdict|TestPolicyHashSeesExceptionFlag|TestRepeatedCodeHasNoDisplay|TestForbiddenRulesJudgeLocations|TestMandatoryChildrenWritten|TestContainedHaveTheirMandatoryElements|TestListsDoNotRepeatCodes|TestNoObjectOnlyWithID|TestNarrativeHasDiv|TestContactPointEdgeUseFromBinding|TestResourceIDHasTheIDGrammar|TestCanonicalsUseThePlaceholderBase|TestCodingVersionOnlyOnFillers|TestUnsourcedOnlyOptionalRequired|TestUnsourcedElementsOnlyInTheirVariant|TestUnsourcedVariantAddsSomething|TestUnresolvedBindingsGolden|TestWholeSystemOfUnloadedCodeSystem|TestLanguageAndMimeTypeFromEnumeratedCodes|TestNotWholeSystem|TestOracleAmbiguousValue|TestDisplayFromConcept|TestDisplayNodesMatchTheirConcept|TestLoadPrecedence|TestTerminologyDefinesNoTypes|TestVersionedIncludeFallsBack|TestExpansionWithinOfficialExpansion|TestExcludeIsApplied|TestIncludeIntersectsItsValueSets|TestIncludeOfValueSetsOnlyIntersects|TestGenPackagesArePinned|TestGeneratedResources|TestNodesResolve|TestTextValuesUnique|TestBindingNodes|TestInstancesHaveAllVariants|TestListsVariantHasSecondCoding|TestEdgesHaveEveryForm|TestJudgeFixture|TestLoadDivergencesRejects|TestForVersion|TestIdentity|TestParseCoreManifest|TestCoreOfOfficialPackages|TestReadIsStrict|TestReadKeepsRawLocation|TestVerdictsRoundTrip|TestReadVerdictsRejects|TestParsePinnedPackages|TestEnvHash|TestBuildHome|TestCheckSummary|TestStale|TestLines|TestParseLog|TestHL7Verdicts|TestPolicyHash|TestCache|TestRunner|TestSourceCompleteness|TestSourceValues|TestSpec|TestReview|TestCore|TestUSCore|TestSelect|TestCARINBB|TestR5Guide|TestConflicts|TestResolution|TestLoserOnly|TestSingleCandidate|TestAbsentExperimental|TestUnsupported|TestNewReports|TestNewWithout|TestFilterOnly|TestADRsHaveVerification|TestADRVerificationSection|TestADRVerificationCitations|TestADRVerificationInventory|TestADRVerificationTargets|TestDateValue|FuzzDateValueRange|TestFromContextTranslates|TestEveryStepIsTranslatedOrFails|TestMatchesFhirpkgOracle|TestLoadRespectsParamsAsGiven|TestTwoVersionsOfAURLFailClosed|TestCoreWins|TestBlockedPair|TestEmbeddedAgainstGoldBefore009|TestEmbeddedMatchesLocks|TestArraysAndBindingsMatchASpecReader|TestEqualComparesEffectiveResolution|TestLoadRejects|TestComposite|TestEqualSees|TestContainedComponent|TestAmbiguousComponent|TestAccessorsReturn|TestMissingCompositeComponent|TestUnsupportedFromContext|TestCARINUnresolved|TestParse|TestModifierMatrix|TestControlParameters|TestNoSilentWidening|TestSplitPrefix|TestNumberApprox|TestWarningKinds|TestReferenceDisplay|TestIdentifierAssignerDisplay|TestComparatorAndModifier|TestMetamorphic|TestQuery|TestMatch|TestRoundTrip|TestCodeImplicitSystemKnownLoss|FuzzMatch|TestAllResourceParameters|TestChain|TestExtractContained|TestResultRoundTrip|TestCompartment|FuzzParseChains|FuzzMatchChains|TestSpecSort|FuzzParseSort|TestSortOracle|TestSpecInclude|TestSpecHierarchy|TestNoVersionFamilyBranches|TestEmbeddedHierarchiesAndResourceTypes|TestFromContextDoesNotClaim|TestIncludeOracle|FuzzParseInclude"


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
    base = subprocess.run(["go", "test", "-tags", "hl7", "-count=1", "-v", "-run", ORACLES, ".", "./datebounds", "./definitions", "./internal/gen", "./internal/hl7", "./ucum", "./query", "./query/escape"], cwd=R,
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
    oracle_pkgs = [MODULE, MODULE + "/datebounds", MODULE + "/definitions", MODULE + "/internal/gen", MODULE + "/internal/hl7", MODULE + "/ucum", MODULE + "/query", MODULE + "/query/escape"]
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
