#!/usr/bin/env python3
# Corre las mutaciones de los oráculos (carta §10, «Los oráculos se prueban con
# mutaciones»; plan 001b §8): cada una inyecta un defecto en una copia del repo
# y comprueba qué suites fallan, con y sin los dorados (modo «solo oráculos»,
# SEARCHINDEX_SKIP_GOLDEN). Escribe docs/evidence/<fecha>-<hora>-mutations.md
# y termina con error si alguna mutación no la detecta ningún oráculo.
#
# Uso: python3 -I scripts/mutations.py [prefijo ...]   (p. ej. E1 G4)
import datetime, os, shutil, subprocess, sys, tempfile

R = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
muts = {
 "E1-extractor-drops-where": [("extractor.go", '"errors"', '"errors"\n\t"regexp"'),
   ("extractor.go", 'expr, err := x.cache.Get(sp.Expression)', 'expr, err := x.cache.Get(regexp.MustCompile(`\\.where\\(([^()]|\\([^()]*\\))*\\)`).ReplaceAllString(sp.Expression, ""))')],
 "E2-loses-second-coding": [("adr001.go", 'if coding, ok := c.(*types.ObjectValue); ok && addCoding(coding, text, kind, add) == produced {\n\t\t\tresult = produced\n\t\t}', 'if coding, ok := c.(*types.ObjectValue); ok && addCoding(coding, text, kind, add) == produced {\n\t\t\tresult = produced\n\t\t\tbreak\n\t\t}')],
 "E3-tokens-to-another-param": [("extractor.go", 'out = x.token(v, func(t Token) { res.Index.addToken(sp.Code, t) })', 'out = x.token(v, func(t Token) { res.Index.addToken(sp.Code+"-x", t) })')],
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
 "G3-gen-first-code-only": [("internal/gen/build.go", '	if len(out) > maxListItems {\n\t\tout = out[:maxListItems]\n\t}\n\treturn out', '	if len(out) > 1 {\n\t\tout = out[:1]\n\t}\n\treturn out')],
 "G4-gen-constant-hash": [("internal/gen/catalog.go", '	return fmt.Sprintf("%08x", h.Sum32())', '	return "00000000"')],
 "G5-gen-no-forms-variant": [("internal/gen/build.go", '	return append(out, lists, forms, edges), nil', '	_ = forms\n\treturn append(out, lists, edges), nil')],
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
 "X9-gen-no-edges-variant": [("internal/gen/build.go", '	return append(out, lists, forms, edges), nil', '	_ = edges\n\treturn append(out, lists, forms), nil')],
 "X10-gen-declared-equals-code": [("internal/gen/build.go", '	declared := t.declared\n', '	declared := t.Code\n')],
 "X11-coding-system-only-dropped": [("adr001.go", 'if !hasSystem && !hasCode && display == "" {', '_ = hasSystem\n\tif !hasCode && display == "" {')],
 "X12-literal-drops-identifier": [("adr001.go", '	r.IdentifierSystem, r.IdentifierValue = system, value\n\tadd(r)', '	if !hasLiteral {\n\t\tr.IdentifierSystem, r.IdentifierValue = system, value\n\t}\n\tadd(r)')],
 "X13-canonical-version-kept": [("adr001.go", 'add(Reference{Kind: KindCanonical, URL: url, Version: version})', '_ = url\n\t\t\tadd(Reference{Kind: KindCanonical, URL: val.Value(), Version: version})')],
 "X14-contactpoint-kind-code": [("adr001.go", '				add(Token{Code: value, Kind: t})\n\t\t\t\treturn produced\n\t\t\t}\n\t\t\treturn empty', '				add(Token{Code: value, Kind: "code"})\n\t\t\t\treturn produced\n\t\t\t}\n\t\t\treturn empty')],
 "X15-gen-no-contactpoint-edge": [("internal/gen/build.go", 'case b.v.edges && code == typeContactPoint:', 'case false && code == typeContactPoint:')],
 "X16-gen-no-reference-edge": [("internal/gen/build.go", '	if b.v.edges {\n\t\tdefer func() { b.edge, b.edgeAt = "", "" }()\n\t\tb.edgeAt = loc\n\t\tb.refIndex++', '	if false {\n\t\tdefer func() { b.edge, b.edgeAt = "", "" }()\n\t\tb.edgeAt = loc\n\t\tb.refIndex++')],
 "X17-display-only-coding-dropped": [("adr001.go", 'if !hasSystem && !hasCode && display == "" {', 'if !hasSystem && !hasCode {')],
 "X18-identifier-type-text-from-coding-display": [("adr001.go", 'tok.Text, _ = typ.ReadString("text")', 'tok.Text, _ = typ.ReadString("text")\n\t\t\t\tif tok.Text == "" {\n\t\t\t\t\ttok.Text = "x"\n\t\t\t\t}')],
 "X19-extra-warning-on-empty-identifier": [("adr001.go", '			if !hasSystem && !hasValue {\n\t\t\t\treturn empty', '			if !hasSystem && !hasValue {\n\t\t\t\tadd(Token{Kind: t})\n\t\t\t\treturn empty')],
 "Y1-gen-concept-notext-keeps-text": [("internal/gen/build.go", 'b.edge, withText = EdgeConceptNoText, false', 'b.edge = EdgeConceptNoText')],
 "Y2-gen-identifier-edge2-gets-typetext": [("internal/gen/build.go", '		return map[string]any{keySystem: sys, keyValue: val, keyType: map[string]any{keyCoding: []any{map[string]any{keyVersion: version}}}}, true', '		tt := "gen " + pathHash(loc) + " edge2"\n\t\tb.leaf(loc+"."+keyType+"."+keyText, typeString, tt, false)\n\t\treturn map[string]any{keySystem: sys, keyValue: val, keyType: map[string]any{keyText: tt, keyCoding: []any{map[string]any{keyVersion: version}}}}, true')],
 "Y3-gen-urn-edge-without-type": [("internal/gen/build.go", '		r[keyType] = target\n\t\tb.leaf(loc+"."+keyType, typeURI, target, true)\n\t\tb.leaf(loc+"."+keyReference, typeString, ref, false)', '		if b.edge == EdgeReferenceAll {\n\t\t\tr[keyType] = target\n\t\t\tb.leaf(loc+"."+keyType, typeURI, target, true)\n\t\t}\n\t\tb.leaf(loc+"."+keyReference, typeString, ref, false)')],
 "Y4-no-empty-warning-for-token": [("extractor.go", '		case empty:\n', '		case empty:\n\t\t\tif sp.Type == paramToken {\n\t\t\t\tbreak\n\t\t\t}\n')],
 "Y5-duplicate-empty-warning": [("extractor.go", '				Reason: "a value of type " + v.Type() + " produced no entries", Value: rawValue(v)})\n', '				Reason: "a value of type " + v.Type() + " produced no entries", Value: rawValue(v)})\n\t\t\tres.Warnings = append(res.Warnings, res.Warnings[len(res.Warnings)-1])\n')],
 "Y7-urn-gets-id": [("adr001.go", '	r.IdentifierSystem, r.IdentifierValue = system, value\n\tadd(r)', '	if r.Kind == KindURN {\n\t\tr.ID = "x"\n\t}\n\tr.IdentifierSystem, r.IdentifierValue = system, value\n\tadd(r)')],
 "Y10-concept-empty-silenced": [("adr001.go", '\tif result == empty && text != "" {', '\tif result == empty && text == "" && len(cc.GetCollection("coding")) > 0 {\n\t\tresult = produced\n\t}\n\tif result == empty && text != "" {')],
 "Y11-identifier-empty-silenced": [("adr001.go", '			if !hasSystem && !hasValue {\n\t\t\t\treturn empty', '			if !hasSystem && !hasValue {\n\t\t\t\treturn produced')],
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
 "H23-policy-hash-ignores-message-id": [("internal/hl7/stale.go", 'fmt.Fprintf(h, "%s\\x00%s\\x00%v\\n", d.MessageID, d.Pattern, d.FHIRVersions)', 'fmt.Fprintf(h, "%s\\x00%v\\n", d.Pattern, d.FHIRVersions)')],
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
 "Q14-stale-ignores-protocol": [("internal/hl7/stale.go", ' || h.Protocol != want.Protocol {', ' {')],
 "W1-urn-type-not-resource-plus-X8": [("internal/gen/build.go", '		r[keyType] = target\n\t\tb.leaf(loc+"."+keyType, typeURI, target, true)\n\t\tb.leaf(loc+"."+keyReference, typeString, ref, false)', '		if b.edge == EdgeReferenceURNType {\n\t\t\ttarget = "http://example.org/gen/" + pathHash(loc)\n\t\t}\n\t\tr[keyType] = target\n\t\tb.leaf(loc+"."+keyType, typeURI, target, b.edge != EdgeReferenceURNType)\n\t\tb.leaf(loc+"."+keyReference, typeString, ref, false)'), ("adr001.go", 'r.Kind != KindContained && r.Kind != KindUnknown {', 'r.Kind != KindContained && r.Kind != KindUnknown && r.Kind != KindURN {')],
 "W2-urn-type-not-resource": [("internal/gen/build.go", '		r[keyType] = target\n\t\tb.leaf(loc+"."+keyType, typeURI, target, true)\n\t\tb.leaf(loc+"."+keyReference, typeString, ref, false)', '		if b.edge == EdgeReferenceURNType {\n\t\t\ttarget = "http://example.org/gen/" + pathHash(loc)\n\t\t}\n\t\tr[keyType] = target\n\t\tb.leaf(loc+"."+keyType, typeURI, target, b.edge != EdgeReferenceURNType)\n\t\tb.leaf(loc+"."+keyReference, typeString, ref, false)')],
 "W3-singleton-path-adds-entry": [("extractor.go", '		res.warn(sp, "evaluation error: "+err.Error())\n\t\treturn', '		res.warn(sp, "evaluation error: "+err.Error())\n\t\tres.Index.addToken(sp.Code, Token{Code: "x"})\n\t\treturn')],
 "W4-edgeat-parent": [("internal/gen/build.go", '		defer func() { b.edge, b.edgeAt = "", "" }()\n\t\tb.edgeAt = loc\n\t\tb.edgeIndex++', '		defer func() { b.edge, b.edgeAt = "", "" }()\n\t\tb.edgeAt = loc[:strings.LastIndex(loc, ".")]\n\t\tb.edgeIndex++')],
}

ORACLES = "TestGeneratedResources|TestNodesResolve|TestTextValuesUnique|TestBindingNodes|TestInstancesHaveAllVariants|TestListsVariantHasSecondCoding|TestEdgesHaveEveryForm|TestJudgeFixture|TestLoadDivergencesRejects|TestForVersion|TestIdentity|TestParseCoreManifest|TestCoreOfOfficialPackages|TestReadIsStrict|TestReadKeepsRawLocation|TestVerdictsRoundTrip|TestReadVerdictsRejects|TestParsePinnedPackages|TestEnvHash|TestBuildHome|TestCheckSummary|TestStale|TestLines|TestParseLog|TestHL7Verdicts|TestPolicyHash|TestCache|TestRunner|TestReview"


def failed(out):
    return [l.split()[2] for l in out.splitlines() if l.startswith("--- FAIL")]


def main():
    only = sys.argv[1:]
    # Antes de la línea base, que tarda: un id mal escrito falla al tiro
    # (ronda final del code review del 001c-2, Fable 1).
    unknown = [o for o in only if not any(n.split("-")[0] == o for n in muts)]
    if unknown:
        sys.exit("unknown mutation ids (use the prefix, e.g. Q6): " + ", ".join(unknown))
    env = dict(os.environ, SEARCHINDEX_PACKAGES=os.path.join(R, ".cache/packages"))
    rows, undetected = [], []
    # Línea base: sin mutar, los oráculos corren y pasan; si no, todo FAIL
    # contaría como detección (ronda 2 del review del 001b-2).
    base = subprocess.run(["go", "test", "-tags", "hl7", "-count=1", "-v", "-run", ORACLES, ".", "./internal/gen", "./internal/hl7"], cwd=R,
                          capture_output=True, text=True, env=dict(env, SEARCHINDEX_SKIP_GOLDEN="1"))
    lines = base.stdout.splitlines()
    if base.returncode != 0 or not any(l.startswith("--- PASS") for l in lines) or any(l.startswith("--- SKIP") for l in lines):
        sys.exit("baseline: the oracles do not run and pass without mutations:\n" + base.stdout[-2000:] + base.stderr[-2000:])
    tmp = tempfile.mkdtemp()
    for name, pairs in muts.items():
        if only and name.split("-")[0] not in only:
            continue
        repo = os.path.join(tmp, "repo")
        shutil.rmtree(repo, ignore_errors=True)
        shutil.copytree(R, repo, ignore=shutil.ignore_patterns(".cache", ".git"))
        os.symlink(os.path.join(R, ".cache"), os.path.join(repo, ".cache"))
        applied = True
        for f, old, new in pairs:
            p = os.path.join(repo, f)
            text = open(p).read()
            if old not in text:
                applied = False
                break
            open(p, "w").write(text.replace(old, new, 1))
        if not applied:
            rows.append((name, "-", "**NOT APPLIED** (the code changed; update the mutation)", ""))
            undetected.append(name)
            continue
        vet = subprocess.run(["go", "vet", "./..."], cwd=repo, capture_output=True, text=True)
        if vet.returncode != 0:
            why = " ".join((vet.stderr or vet.stdout).strip().splitlines()[:2])[:200].replace("|", "/")
            rows.append((name, "-", f"**DOES NOT COMPILE** (fix the mutation): {why}", ""))
            undetected.append(name)
            continue
        unit = failed(subprocess.run(["go", "test", "-count=1", "./..."], cwd=repo, capture_output=True, text=True).stdout)
        out = subprocess.run(["go", "test", "-tags", "hl7", "-count=1", "-v", "-run", ORACLES, ".", "./internal/gen", "./internal/hl7"], cwd=repo,
                             capture_output=True, text=True, env=dict(env, SEARCHINDEX_SKIP_GOLDEN="1")).stdout
        # El repo sin mutar pasa todos los oráculos, así que cualquier --- FAIL
        # de un oráculo que corrió es una detección; un skip no corre.
        ran = any(l.startswith(("--- PASS", "--- FAIL")) for l in out.splitlines())
        oracles = [] if not ran else [l.split()[2] for l in out.splitlines() if l.startswith("--- FAIL") and "/" not in l.split()[2]]
        rows.append((name, str(len(unit)), ", ".join(oracles) or "**none**", ""))
        if not oracles:
            undetected.append(name)
        print(f"{name}: unit tests failing {len(unit)}; oracles failing {oracles}", flush=True)
    shutil.rmtree(tmp, ignore_errors=True)
    stamp = datetime.datetime.now().strftime("%Y-%m-%d-%H%M")
    head = subprocess.run(["git", "rev-parse", "--short", "HEAD"], cwd=R, capture_output=True, text=True).stdout.strip()
    dirty = subprocess.run(["git", "status", "--porcelain"], cwd=R, capture_output=True, text=True).stdout.strip()
    os.makedirs(os.path.join(R, "docs", "evidence"), exist_ok=True)
    path = os.path.join(R, "docs", "evidence", stamp + "-mutations.md")
    with open(path, "w") as f:
        f.write(f"# Mutations {stamp}\n\nGenerated by `make mutations` at commit `{head}`" + (" (with uncommitted changes)" if dirty else "") + ".\n\n")
        f.write("Oracles are run without the golden files (SEARCHINDEX_SKIP_GOLDEN=1): the oracles first run without mutations and must pass (the baseline); then a mutation counts as detected only if an oracle ran and failed (not a skip). The unit column runs without packages, so it excludes the tests that need them.\n\n")
        f.write("| Mutation | Unit tests failing | Oracles failing (no golden) |\n| --- | --- | --- |\n")
        for name, unit, oracles, _ in rows:
            f.write(f"| {name} | {unit} | {oracles} |\n")
        f.write("\n" + (f"**Undetected:** {', '.join(undetected)}\n" if undetected else "All mutations detected by an oracle.\n"))
    print(path)
    sys.exit(1 if undetected else 0)


if __name__ == "__main__":
    main()
