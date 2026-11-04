#!/usr/bin/env python3
"""Oráculo independiente de los conflictos de SearchParameter (plan 006 §3).

No usa el paquete definitions: lee los .tgz de los packages FHIR que se pasan
como argumentos (el núcleo primero) y calcula, por cada tipo concreto, los
códigos con más de un SearchParameter candidato (por la base del SearchParameter
o por la cadena baseDefinition del tipo), y los resuelve con R1 y R0 de la
ADR-009. Escribe en la salida estándar la lista de conflictos como JSON, con los
nombres de campo de searchindex.Conflict. No aplica Select: los ganadores con
Select salen de los casos a mano.

Uso: python3 -I scripts/oracle_conflicts.py hl7.fhir.r4.core-4.0.1.tgz [guía.tgz ...]
"""
import collections
import json
import os
import sys
import tarfile


def read_package(path):
    """Los recursos JSON del primer nivel del package, como dicts."""
    out = []
    with tarfile.open(path) as t:
        for m in t.getmembers():
            if not m.isfile() or os.path.dirname(m.name) != "package" or not m.name.endswith(".json"):
                continue
            if os.path.basename(m.name) == "package.json":
                continue
            try:
                d = json.load(t.extractfile(m))
            except ValueError:
                continue
            if isinstance(d, dict) and "resourceType" in d:
                out.append(d)
    return out


def main(paths):
    sps = {}      # url -> SearchParameter
    bases = {}    # tipo -> tipo base (baseDefinition)
    concrete = set()
    for p in paths:
        for d in read_package(p):
            rt = d["resourceType"]
            if rt == "SearchParameter" and d.get("code"):
                prev = sps.get(d["url"])
                if prev is not None and prev != d:
                    # La cascada por URL repetida es de LoadPackages, no de este oráculo.
                    sys.exit("oracle: URL %s repeated with different content" % d["url"])
                sps[d["url"]] = d
            elif rt == "StructureDefinition" and d.get("kind") == "resource" and d.get("derivation") == "specialization":
                if d.get("baseDefinition"):
                    bases[d["type"]] = d["baseDefinition"].rsplit("/", 1)[-1]
                if not d.get("abstract"):
                    concrete.add(d["type"])

    def chain(t):
        c = [t]
        while t in bases and bases[t] not in c:
            t = bases[t]
            c.append(t)
        return c

    out = []
    for t in sorted(concrete):
        ch = chain(t)
        by_code = collections.defaultdict(list)  # code -> [(nivel, sp)]
        for url in sorted(sps):
            sp = sps[url]
            levels = [i for i, b in enumerate(ch) if b in sp.get("base", [])]
            if levels:
                by_code[sp["code"]].append((min(levels), sp))
        for code, cands in by_code.items():
            if len(cands) < 2:
                continue
            # R1: los experimental:true pierden si hay alguno que no lo es.
            rest = [c for c in cands if not c[1].get("experimental", False)] or cands
            winner, rule = None, "unresolved"
            if len(rest) < len(cands) and len(rest) == 1:
                winner, rule = rest[0][1]["url"], "not-experimental"
            else:
                # R0: el más cercano en la cadena.
                near = min(l for l, _ in rest)
                at = [c for c in rest if c[0] == near]
                if len(at) == 1:
                    winner, rule = at[0][1]["url"], "closest-base"
            out.append({
                "ResourceType": t,
                "Code": code,
                "URLs": sorted(c[1]["url"] for c in cands),
                "Winner": winner or "",
                "Rule": rule,
            })
    out.sort(key=lambda c: (c["ResourceType"], c["Code"]))
    json.dump(out, sys.stdout)


if __name__ == "__main__":
    if len(sys.argv) < 2:
        sys.exit(__doc__)
    main(sys.argv[1:])
