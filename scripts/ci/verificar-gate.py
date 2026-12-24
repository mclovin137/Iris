#!/usr/bin/env python3
"""Gate agregador da CI: exige `success` em todos os jobs obrigatórios.

Uso: NEEDS='<toJSON(needs)>' python3 scripts/ci/verificar-gate.py job1 job2 ...
`NEEDS` vem por env (nunca interpolado no `run`). Saída: 0 aprova; 1 recusa; 2 uso inválido.
Recusa job ausente, resultado diferente de success (skipped, cancelled, failure, desconhecido),
job em `needs` fora da lista (lista desatualizada) e entrada malformada.
"""
import json
import os
import re
import sys

NOME = re.compile(r"[A-Za-z0-9_-]+")


def recusar(msg):
    print(f"gate: {msg}", file=sys.stderr)
    return 1


def main(argv):
    jobs = argv[1:]
    if not jobs:
        print("uso: verificar-gate.py <job> [<job> ...]", file=sys.stderr)
        return 2
    invalidos = [j for j in jobs if not NOME.fullmatch(j)]
    if invalidos or len(set(jobs)) != len(jobs):
        print(f"gate: argumentos inválidos ou duplicados: {invalidos or 'duplicado'}", file=sys.stderr)
        return 2
    bruto = os.environ.get("NEEDS", "")
    if not bruto.strip():
        return recusar("NEEDS ausente ou vazio")
    try:
        needs = json.loads(bruto)
    except ValueError:
        return recusar("NEEDS não é JSON válido")
    if not isinstance(needs, dict):
        return recusar("NEEDS não é um objeto")
    falhas = []
    for job in jobs:
        info = needs.get(job)
        if info is None:
            falhas.append(f"{job!r}: ausente em needs")
            continue
        resultado = info.get("result") if isinstance(info, dict) else None
        if not isinstance(resultado, str):
            falhas.append(f"{job!r}: resultado ausente ou malformado")
            continue
        print(f"{job}={resultado}" if resultado == "success" else f"{job}={resultado!r}")
        if resultado != "success":
            falhas.append(f"{job!r}: resultado {resultado!r}")
    for extra in sorted(set(needs) - set(jobs)):
        falhas.append(f"{extra!r}: está em needs mas não na lista obrigatória (lista desatualizada)")
    for f in falhas:
        print("gate: " + f, file=sys.stderr)
    return 1 if falhas else 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))
