#!/usr/bin/env python3
"""Métricas de qualidade informativas: complexidade, duplicação e cobertura de linhas (stdlib + lizard).

Uso:
  metricas-qualidade.py [--raiz DIR]

Imprime uma tabela Markdown em stdout e, se GITHUB_STEP_SUMMARY existir, anexa a mesma tabela ao resumo
do job. Não decide gate: só números. O lizard (complexidade e duplicação) roda como subprocesso
`python -m lizard` com o mesmo interpretador, sem shell e com cwd num diretório temporário vazio, para que
nenhum módulo da raiz analisada seja importado no lugar do lizard; o lizard só lê texto, não executa o
código analisado. Exclusões (-x) ancoradas na raiz absoluta. Nomes vindos do repositório são escapados
(HTML, Markdown, controle) e truncados antes de entrar na tabela.
Cobertura: primeiro relatório existente entre coverage.xml, coverage/cobertura-coverage.xml (Cobertura),
target/site/jacoco/jacoco.xml (JaCoCo) e coverage.lcov (LCOV). Relatório que é (ou passa por) link simbólico ou maior que
50 MB fica indisponível. O XML é lido com ElementTree (expat da stdlib, que não busca DTD externa e
limita expansão de entidades).

Saídas: 0 todas as métricas impressas (cobertura "sem relatório" conta como impressa); 1 alguma métrica
indisponível (lizard ausente ou com falha, formato não reconhecido, relatório recusado); 2 uso inválido.
"""
from __future__ import annotations

import argparse
import csv
import glob
import html
import io
import os
import re
import stat
import subprocess
import sys
import tempfile
import unicodedata
import xml.etree.ElementTree as ET
from pathlib import Path

IGNORADOS = (".git", "node_modules", ".venv", "venv", "target", "build", "dist", "vendor", "__pycache__")
RELATORIOS = (("coverage.xml", "cobertura"), ("coverage/cobertura-coverage.xml", "cobertura"),
              ("target/site/jacoco/jacoco.xml", "jacoco"), ("coverage.lcov", "lcov"))
LIMITE_RELATORIO = 50 * 1024 * 1024
TIMEOUT_LIZARD = 900
TOP = 5
LIMITE_CELULA = 200
# Categorias removidas: Cc (C0, DEL, C1), Cf (formatação: bidi, zero-width, ALM, BOM, tags), Zl e Zp
# (separadores de linha/parágrafo). Reordenam ou escondem texto no resumo do job.
CATEGORIAS_REMOVIDAS = frozenset({"Cc", "Cf", "Zl", "Zp"})
MARKDOWN = re.compile(r"[|\[\]()`*_]")
TAXA_DUP = re.compile(r"^Total duplicate rate:\s*([0-9]+(?:\.[0-9]+)?)%\s*$", re.MULTILINE)


class Indisponivel(Exception):
    pass


def exclusoes(raiz: Path) -> list[str]:
    """-x ancorados na raiz absoluta: o lizard casa com fnmatch o caminho inteiro, então um padrão solto
    como */build/* excluiria tudo quando a própria raiz estivesse sob uma pasta build/."""
    base = glob.escape(str(raiz).rstrip("/"))
    return [a for d in IGNORADOS for a in ("-x", f"{base}/{d}/*", "-x", f"{base}/*/{d}/*")]


def lizard(raiz: Path, *args: str) -> subprocess.CompletedProcess:
    # cwd vazio: com -m, o diretório atual entra em sys.path[0]; na CI ele seria a raiz analisada, e um
    # lizard.py (ou pacote lizard/) do repositório tomaria o lugar da ferramenta.
    try:
        with tempfile.TemporaryDirectory(prefix="metricas-cwd-") as vazio:
            return subprocess.run([sys.executable, "-m", "lizard", *args, *exclusoes(raiz), str(raiz)],
                                  capture_output=True, text=True, timeout=TIMEOUT_LIZARD, check=False, cwd=vazio)
    except subprocess.TimeoutExpired as exc:
        raise Indisponivel(f"lizard excedeu {TIMEOUT_LIZARD}s") from exc
    except OSError as exc:
        raise Indisponivel(f"falha ao executar o lizard: {exc.strerror}") from exc


def checar_execucao(r: subprocess.CompletedProcess) -> None:
    if "No module named lizard" in r.stderr:
        raise Indisponivel("lizard ausente")
    if r.returncode not in (0, 1):
        raise Indisponivel(f"lizard saiu com código {r.returncode}")


def relativo(arquivo: str, raiz: Path) -> str:
    p = Path(arquivo)
    if p.is_absolute():
        for base in (raiz, raiz.resolve()):
            try:
                return p.relative_to(base).as_posix()
            except ValueError:
                continue
        return p.as_posix()
    return p.as_posix().removeprefix("./")


def complexidade(raiz: Path) -> dict:
    r = lizard(raiz, "--csv")
    checar_execucao(r)
    if r.returncode != 0 and not r.stdout.strip():
        raise Indisponivel(f"lizard saiu com código {r.returncode} sem saída")
    funcoes = []
    try:
        for linha in csv.reader(io.StringIO(r.stdout)):
            if not linha:
                continue
            if len(linha) != 11:
                raise ValueError
            funcoes.append((int(linha[1]), relativo(linha[6], raiz), int(linha[9]), linha[7]))
    except ValueError as exc:
        raise Indisponivel("formato não reconhecido") from exc
    ccns = [f[0] for f in funcoes]
    top = sorted(funcoes, key=lambda f: (-f[0], f[1], f[2]))[:TOP]
    return {"n": len(funcoes), "media": sum(ccns) / len(ccns) if ccns else None,
            "max": max(ccns) if ccns else None, "top": top}


def duplicacao(raiz: Path) -> dict:
    r = lizard(raiz, "-Eduplicate")
    checar_execucao(r)
    m = TAXA_DUP.search(r.stdout)
    if not m:
        raise Indisponivel("formato não reconhecido")
    blocos = sum(1 for l in r.stdout.splitlines() if l.strip() == "Duplicate block:")
    return {"taxa": float(m.group(1)), "blocos": blocos}


def _sem_link(raiz: Path, rel: str) -> bool:
    """True se o caminho existe; Indisponivel se algum componente for link simbólico ou não regular."""
    atual = raiz
    partes = rel.split("/")
    for i, parte in enumerate(partes):
        atual = atual / parte
        try:
            st = os.lstat(atual)
        except FileNotFoundError:
            return False
        if stat.S_ISLNK(st.st_mode):
            raise Indisponivel(f"{rel}: link simbólico recusado")
        ultimo = i == len(partes) - 1
        if ultimo and not stat.S_ISREG(st.st_mode):
            raise Indisponivel(f"{rel}: não é arquivo regular")
        if not ultimo and not stat.S_ISDIR(st.st_mode):
            return False
    return True


def ler_relatorio(caminho: Path, rel: str) -> bytes:
    fd = os.open(caminho, os.O_RDONLY | getattr(os, "O_NOFOLLOW", 0))
    with os.fdopen(fd, "rb") as fh:
        if os.fstat(fh.fileno()).st_size > LIMITE_RELATORIO:
            raise Indisponivel(f"{rel}: maior que 50 MB")
        dados = fh.read(LIMITE_RELATORIO + 1)
    if len(dados) > LIMITE_RELATORIO:
        raise Indisponivel(f"{rel}: maior que 50 MB")
    return dados


def taxa_lcov(dados: bytes) -> float:
    """Soma LH/LF dos registros completos sem interpretar os caminhos SF."""
    atingidas = encontradas = registros = 0
    contagens = None
    for linha in io.BytesIO(dados):
        linha = linha.rstrip(b"\r\n")
        campo, _, valor = linha.partition(b":")
        if campo == b"SF":
            if contagens is not None or not valor.strip():
                raise ValueError
            contagens = {}
        elif campo in (b"LH", b"LF"):
            if contagens is None or campo in contagens or not re.fullmatch(rb"[0-9]{1,12}", valor):
                raise ValueError
            contagens[campo] = int(valor)
        elif linha == b"end_of_record":
            if contagens is None or len(contagens) != 2 or contagens[b"LH"] > contagens[b"LF"]:
                raise ValueError
            atingidas += contagens[b"LH"]
            encontradas += contagens[b"LF"]
            registros += 1
            contagens = None
    if contagens is not None or registros == 0:
        raise ValueError
    return 100 * atingidas / encontradas if encontradas else 0.0


def taxa_xml(dados: bytes, formato: str) -> float:
    xml = ET.fromstring(dados)
    if formato == "cobertura":
        if xml.tag != "coverage":
            raise ValueError
        return float(xml.attrib["line-rate"]) * 100
    if xml.tag != "report":
        raise ValueError
    linha = next(c for c in xml.findall("counter") if c.get("type") == "LINE")
    cob, perd = int(linha.attrib["covered"]), int(linha.attrib["missed"])
    return 100 * cob / (cob + perd) if cob + perd else 0.0


def cobertura(raiz: Path) -> dict | None:
    for rel, formato in RELATORIOS:
        if not _sem_link(raiz, rel):
            continue
        dados = ler_relatorio(raiz / rel, rel)
        try:
            pct = taxa_lcov(dados) if formato == "lcov" else taxa_xml(dados, formato)
        except (ET.ParseError, ValueError, KeyError, StopIteration) as exc:
            raise Indisponivel(f"{rel}: formato não reconhecido") from exc
        if not 0 <= pct <= 100:
            raise Indisponivel(f"{rel}: valor fora de 0–100%")
        return {"pct": pct, "arquivo": rel}
    return None


def medir(nome: str, funcao, raiz: Path, falhas: list) -> object:
    try:
        return funcao(raiz)
    except Indisponivel as exc:
        falhas.append(f"{nome}: {exc}")
        return exc


def _celula(texto: str) -> str:
    """Neutraliza texto vindo do repositório analisado (nomes de arquivo e de função) para o resumo do job:
    sem controle, truncado, HTML escapado e Markdown literal."""
    texto = "".join(c for c in texto if unicodedata.category(c) not in CATEGORIAS_REMOVIDAS)
    if len(texto) > LIMITE_CELULA:
        texto = texto[:LIMITE_CELULA] + "…"
    texto = html.escape(texto).replace("\\", "\\\\")
    return MARKDOWN.sub(r"\\\g<0>", texto)


def tabela(comp, dup, cob) -> str:
    linhas = ["## Métricas de qualidade (informativo)", "", "| Métrica | Valor |", "|---|---|"]
    if isinstance(comp, Indisponivel):
        linhas.append(f"| Complexidade | indisponível ({_celula(str(comp))}) |")
    else:
        media = "-" if comp["media"] is None else format(comp["media"], ".1f")
        maximo = "-" if comp["max"] is None else comp["max"]
        linhas += [f"| Funções analisadas | {comp['n']} |", f"| CCN médio | {media} |", f"| CCN máximo | {maximo} |"]
    if isinstance(dup, Indisponivel):
        linhas += [f"| Duplicação (taxa total) | indisponível ({_celula(str(dup))}) |",
                   "| Blocos duplicados | indisponível |"]
    else:
        linhas += [f"| Duplicação (taxa total) | {dup['taxa']:.1f}% |", f"| Blocos duplicados | {dup['blocos']} |"]
    if isinstance(cob, Indisponivel):
        linhas.append(f"| Cobertura de linhas | indisponível ({_celula(str(cob))}) |")
    elif cob is None:
        linhas.append("| Cobertura de linhas | sem relatório |")
    else:
        linhas.append(f"| Cobertura de linhas | {cob['pct']:.1f}% ({_celula(cob['arquivo'])}) |")
    if not isinstance(comp, Indisponivel) and comp["top"]:
        linhas += ["", f"### {TOP} funções de maior CCN", "", "| Arquivo:linha | Função | CCN |", "|---|---|---|"]
        linhas += [f"| {_celula(f'{arq}:{ini}')} | {_celula(nome)} | {ccn} |" for ccn, arq, ini, nome in comp["top"]]
    return "\n".join(linhas) + "\n"


def main() -> int:
    ap = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    ap.add_argument("--raiz", default=".", help="diretório analisado (padrão: diretório atual)")
    a = ap.parse_args()
    raiz = Path(os.path.abspath(a.raiz))
    if not raiz.is_dir():
        print(f"raiz inexistente: {a.raiz}", file=sys.stderr)
        return 2
    falhas: list[str] = []
    comp = medir("complexidade", complexidade, raiz, falhas)
    dup = medir("duplicação", duplicacao, raiz, falhas)
    cob = medir("cobertura", cobertura, raiz, falhas)
    saida = tabela(comp, dup, cob)
    sys.stdout.write(saida)
    resumo = os.environ.get("GITHUB_STEP_SUMMARY")
    if resumo:
        with open(resumo, "a", encoding="utf-8") as fh:
            fh.write(saida)
    for f in falhas:
        print(f"métrica indisponível — {f}", file=sys.stderr)
    return 1 if falhas else 0


if __name__ == "__main__":
    sys.exit(main())
