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
 "G5-gen-no-forms-variant": [("internal/gen/build.go", '	return append(out, lists, forms), nil', '	_ = forms\n\treturn append(out, lists), nil')],
 "N1-identifier-system-from-type": [("adr001.go", '			add(tok)\n\t\t\treturn produced', '			if len(tok.Types) > 0 {\n\t\t\t\ttok.System = tok.Types[0].System\n\t\t\t}\n\t\t\tadd(tok)\n\t\t\treturn produced')],
 "N2-identifier-code-from-type": [("adr001.go", '			add(tok)\n\t\t\treturn produced', '			if len(tok.Types) > 0 {\n\t\t\t\ttok.Code = tok.Types[0].Code\n\t\t\t}\n\t\t\tadd(tok)\n\t\t\treturn produced')],
 "N3-string-includes-code-children": [("adr001.go", 'if x.model.TypeOf(path+"."+name) != typeString {', 'if t := x.model.TypeOf(path + "." + name); t != typeString && t != "code" {')],
 "N4-canonical-keeps-version": [("adr001.go", 'url, version, _ := strings.Cut(val.Value(), "|")', 'url, version := val.Value(), ""\n\t\t\t_ = strings.Cut')],
 "N5-absolute-as-relative": [("reference.go", '		if t, id, v, ok := typedTail(segs[1:], isResource); ok {\n\t\t\tr.Type, r.ID, r.Version = t, id, v', '		if t, id, v, ok := typedTail(segs[1:], isResource); ok {\n\t\t\tr.Kind = KindRelative\n\t\t\tr.Type, r.ID, r.Version = t, id, v')],
 "N9-gen-everything-from-binding": [("internal/gen/build.go", 'Value: fmt.Sprint(v), FromBinding: fromBinding})\n}', 'Value: fmt.Sprint(v), FromBinding: true})\n}')],
 "N10-gen-constant-bound-system": [("internal/gen/catalog.go", 'func systemFor(loc string) string { return placeholderSystem + "." + pathNumber(loc) }', 'func systemFor(loc string) string { return placeholderSystem }'),
   ("internal/gen/build.go", '		b.leaf(codingLoc+"."+keySystem, typeURI, system, false)', '		b.leaf(codingLoc+"."+keySystem, typeURI, system, true)')],
}

ORACLES = "TestGeneratedResources|TestNodesResolve|TestTextValuesUnique|TestBindingNodes|TestInstancesHaveAllVariants"


def failed(out):
    return [l.split()[2] for l in out.splitlines() if l.startswith("--- FAIL")]


def main():
    only = sys.argv[1:]
    env = dict(os.environ, SEARCHINDEX_PACKAGES=os.path.join(R, ".cache/packages"))
    rows, undetected = [], []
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
            rows.append((name, "NOT APPLIED (the code changed; update the mutation)", "", ""))
            undetected.append(name)
            continue
        vet = subprocess.run(["go", "vet", "./..."], cwd=repo, capture_output=True, text=True)
        if vet.returncode != 0:
            rows.append((name, "DOES NOT COMPILE (fix the mutation)", "", ""))
            undetected.append(name)
            continue
        unit = failed(subprocess.run(["go", "test", "-count=1", "./..."], cwd=repo, capture_output=True, text=True).stdout)
        oracles = failed(subprocess.run(["go", "test", "-count=1", "-run", ORACLES, ".", "./internal/gen"], cwd=repo,
                                        capture_output=True, text=True, env=dict(env, SEARCHINDEX_SKIP_GOLDEN="1")).stdout)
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
        f.write("Oracles are run without the golden files (SEARCHINDEX_SKIP_GOLDEN=1): a mutation counts as detected only if an oracle fails.\n\n")
        f.write("| Mutation | Unit tests failing | Oracles failing (no golden) |\n| --- | --- | --- |\n")
        for name, unit, oracles, _ in rows:
            f.write(f"| {name} | {unit} | {oracles} |\n")
        f.write("\n" + (f"**Undetected:** {', '.join(undetected)}\n" if undetected else "All mutations detected by an oracle.\n"))
    print(path)
    sys.exit(1 if undetected else 0)


if __name__ == "__main__":
    main()
