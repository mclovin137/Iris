#!/usr/bin/env python3
"""Classifica severidade de auditorias e abre PRs de atualização segura (stdlib, sem rede própria).

Subcomandos:
  severidade [--npm f] [--pip f] [--osv f]   imprime a maior severidade
  bases --severidade S                       imprime as bases dos PRs (crítico: dev e produção)
  atualizar --severidade S [--dry-run]       aplica correção segura e abre PR(s) via gh

Falha fechada: sem gh, sem token ou sem repositório git, nada é feito (código 2).
"""
import argparse
import datetime as dt
import json
import os
import shutil
import subprocess
import sys
from pathlib import Path

SEVERIDADES = ("nenhuma", "baixa", "moderada", "alta", "critica")
MARCA_LIB = "Última atualização automática de dependências:"


def maior(*valores):
    return max(valores or ("nenhuma",), key=SEVERIDADES.index)


def escolher_bases(severidade, dev="dev", producao="main"):
    """Crítico: PR para dev e também para produção. Demais: somente dev."""
    return [dev, producao] if severidade == "critica" else [dev]


def severidade_npm(dados):
    c = dados.get("metadata", {}).get("vulnerabilities", {})
    for chave, nome in (("critical", "critica"), ("high", "alta"), ("moderate", "moderada"), ("low", "baixa")):
        if c.get(chave, 0) > 0:
            return nome
    return "nenhuma"


def severidade_pip(dados):
    deps = dados.get("dependencies", dados) if isinstance(dados, dict) else dados
    # pip-audit não informa severidade: qualquer vulnerabilidade conta como alta (conservador).
    return "alta" if any(d.get("vulns") for d in deps) else "nenhuma"


def _nota(valor):
    try:
        return float(valor)
    except (TypeError, ValueError):
        return None


def severidade_osv(dados):
    resultado = "nenhuma"
    for r in dados.get("results", []):
        for pacote in r.get("packages", []):
            achou = False
            for grupo in pacote.get("groups", []):
                achou = True
                nota = _nota(grupo.get("max_severity"))
                if nota is None:
                    resultado = maior(resultado, "alta")  # sem nota: conservador
                elif nota >= 9:
                    resultado = maior(resultado, "critica")
                elif nota >= 7:
                    resultado = maior(resultado, "alta")
                elif nota >= 4:
                    resultado = maior(resultado, "moderada")
                else:
                    resultado = maior(resultado, "baixa")
            if not achou and pacote.get("vulnerabilities"):
                resultado = maior(resultado, "alta")
    return resultado


def _json(caminho):
    return json.loads(Path(caminho).read_text(encoding="utf-8"))


def cmd_severidade(args):
    partes = []
    for chave, fn in (("npm", severidade_npm), ("pip", severidade_pip), ("osv", severidade_osv)):
        caminho = getattr(args, chave)
        if caminho:
            partes.append(fn(_json(caminho)))
    print(maior(*partes))
    return 0


def cmd_bases(args):
    print(" ".join(escolher_bases(args.severidade, args.dev, args.producao)))
    return 0


def rodar(cmd, check=True, capture=False):
    return subprocess.run(cmd, check=check, text=True, capture_output=capture)


def atualizar_lib(data):
    lib = Path("docs/lib.md")
    if not lib.exists():
        return
    linhas = [l for l in lib.read_text(encoding="utf-8").splitlines() if not l.startswith(MARCA_LIB)]
    while linhas and not linhas[-1].strip():
        linhas.pop()
    linhas += ["", f"{MARCA_LIB} {data}. Conferir versões nos manifests/lockfiles do PR."]
    lib.write_text("\n".join(linhas) + "\n", encoding="utf-8")


def aplicar_correcoes():
    # Somente correções compatíveis; nunca --force nem major.
    if Path("package-lock.json").exists() and shutil.which("npm"):
        rodar(["npm", "audit", "fix"], check=False)
    if Path("requirements.txt").exists() and shutil.which("pip-audit"):
        rodar(["pip-audit", "--fix", "-r", "requirements.txt"], check=False)


def cmd_atualizar(args):
    token = os.environ.get("GH_TOKEN") or os.environ.get("GITHUB_TOKEN")
    if not shutil.which("gh") or not token:
        print("erro: gh e GH_TOKEN/GITHUB_TOKEN são obrigatórios (falha fechada)", file=sys.stderr)
        return 2
    if rodar(["git", "rev-parse", "--git-dir"], check=False, capture=True).returncode != 0:
        print("erro: fora de repositório git", file=sys.stderr)
        return 2
    if args.severidade not in SEVERIDADES[1:]:
        print("nada a atualizar (sem severidade)")
        return 0
    os.environ.setdefault("GIT_AUTHOR_NAME", "dependencias-bot")
    os.environ.setdefault("GIT_AUTHOR_EMAIL", "dependencias-bot@users.noreply.github.com")
    os.environ.setdefault("GIT_COMMITTER_NAME", os.environ["GIT_AUTHOR_NAME"])
    os.environ.setdefault("GIT_COMMITTER_EMAIL", os.environ["GIT_AUTHOR_EMAIL"])
    data = args.data or dt.date.today().isoformat()
    critico = args.severidade == "critica"
    for base in escolher_bases(args.severidade, args.dev, args.producao):
        branch = f"deps/{data}" + ("" if base == args.dev else f"-{base}")
        if args.dry_run:
            print(f"[dry-run] {branch} -> {base}")
            continue
        existente = rodar(["gh", "pr", "list", "--head", branch, "--state", "open", "--json", "number"],
                          capture=True).stdout.strip()
        if existente not in ("", "[]"):
            print(f"PR já aberto para {branch}")
            continue
        rodar(["git", "fetch", "origin", base])
        rodar(["git", "checkout", "-B", branch, f"origin/{base}"])
        aplicar_correcoes()
        if not rodar(["git", "status", "--porcelain"], capture=True).stdout.strip():
            print(f"sem correção automática para {base}")
            continue
        atualizar_lib(data)
        rodar(["git", "add", "-A"])
        rodar(["git", "commit", "-m", f"chore(deps): atualização segura de dependências ({data})"])
        rodar(["git", "push", "-u", "origin", branch])
        labels = ["dependencias", "seguranca"] + (["seguranca-critica"] if critico and base != args.dev else [])
        for lb in labels:
            rodar(["gh", "label", "create", lb, "--force"], check=False, capture=True)
        corpo = (f"Atualização segura automática (severidade máxima: {args.severidade}). "
                 "Correções compatíveis (sem major); revisar diff dos manifests/lockfiles e `docs/lib.md`.")
        cmd = ["gh", "pr", "create", "--base", base, "--head", branch,
               "--title", f"chore(deps): atualização segura de dependências ({data})", "--body", corpo]
        for lb in labels:
            cmd += ["--label", lb]
        rodar(cmd)
    return 0


def main(argv=None):
    p = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    sub = p.add_subparsers(dest="cmd", required=True)
    s = sub.add_parser("severidade")
    for k in ("npm", "pip", "osv"):
        s.add_argument(f"--{k}")
    s.set_defaults(fn=cmd_severidade)
    for nome, fn in (("bases", cmd_bases), ("atualizar", cmd_atualizar)):
        q = sub.add_parser(nome)
        q.add_argument("--severidade", required=True, choices=SEVERIDADES)
        q.add_argument("--dev", default="dev")
        q.add_argument("--producao", default="main")
        if nome == "atualizar":
            q.add_argument("--data")
            q.add_argument("--dry-run", action="store_true")
        q.set_defaults(fn=fn)
    args = p.parse_args(argv)
    return args.fn(args)


if __name__ == "__main__":
    sys.exit(main())
