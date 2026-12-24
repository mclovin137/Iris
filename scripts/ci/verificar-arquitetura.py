#!/usr/bin/env python3
"""Verifica fronteiras de import declaradas em docs/arquitetura/restricoes.json.

Uso: python3 -I verificar-arquitetura.py --raiz <dir> [--se-existir] [--semear]

Saída: 0 sem violação; 1 com violação (uma linha `RA-001 caminho:linha importa destino` por achado) ou, com
--semear, quando todas as regras detectaram a violação semeada em memória; 2 para erro de entrada, limite
estourado ou arquivo que não pôde ser analisado. Erro nunca vira "limpo".

Só stdlib, sem importar módulos do Puck: roda isolado na CI do consumidor. Não executa código do projeto
(Python só por ast.parse), não segue symlink, não usa rede nem subprocess e não grava nada.
"""

import argparse
import ast
import json
import os
import posixpath
import re
import stat
import sys
from fnmatch import fnmatchcase

LIMITE_ARQUIVOS = 20_000
LIMITE_BYTES_ARQUIVO = 1024 * 1024
LIMITE_RESTRICOES = 256 * 1024
RESTRICOES = "docs/arquitetura/restricoes.json"
IGNORADOS = {"node_modules", "venv", ".venv", "__pycache__", "dist", "build", "target"}
LINGUAGENS = {".py": "python", ".java": "java",
              **dict.fromkeys((".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs"), "js")}
EXT_JS = (".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs")
ID_REGRA = re.compile(r"RA-[0-9]{3}")
CHAVES_TOPO = {"versao", "raizes", "regras"}
CHAVES_REGRA = {"id", "fonte", "de", "nao_importa", "excecoes"}
LINGUAGENS_RAIZ = {"python", "java"}
JS_PADROES = [
    re.compile(r"""\bimport\s+(?=\S)(?:[^'";()]{0,4000}?(?<!\s)\s+from\s*)?(['"])([^'"\n]+)\1"""),
    re.compile(r"""\bexport\s+(?=\S)[^'";()]{0,4000}?(?<!\s)\s+from\s*(['"])([^'"\n]+)\1"""),
    re.compile(r"""\brequire\s*\(\s*(['"])([^'"\n]+)\1\s*\)"""),
    re.compile(r"""\bimport\s*\(\s*(['"])([^'"\n]+)\1\s*\)"""),
]
JAVA_IMPORT = re.compile(r"^[ \t]*import\s+(static\s+)?([A-Za-z_$][\w$]*(?:\s*\.\s*[A-Za-z_$][\w$]*)*)"
                         r"(\s*\.\s*\*)?\s*;", re.MULTILINE)
IDENT_JAVA = re.compile(r"[A-Za-z_$][\w$]*")


class Erro(Exception):
    pass


def esc(texto):
    """Texto seguro para uma linha de log: sem quebra crua nem caractere de controle."""
    return repr(str(texto))[1:-1]


# --- Leitura segura ------------------------------------------------------------------------------------

def ler_regular(raiz, rel, limite):
    """Bytes de um arquivo regular sob a raiz, sem seguir symlink em nenhum componente; None se ausente."""
    atual = raiz
    partes = rel.split("/")
    for i, parte in enumerate(partes):
        atual = os.path.join(atual, parte)
        try:
            info = os.lstat(atual)
        except FileNotFoundError:
            return None
        if stat.S_ISLNK(info.st_mode):
            raise Erro(f"{esc(rel)}: symlink recusado")
        if i < len(partes) - 1 and not stat.S_ISDIR(info.st_mode):
            raise Erro(f"{esc(rel)}: componente não é diretório")
    fd = os.open(atual, os.O_RDONLY | getattr(os, "O_NOFOLLOW", 0) | getattr(os, "O_NONBLOCK", 0))
    try:
        info = os.fstat(fd)
        if not stat.S_ISREG(info.st_mode):
            raise Erro(f"{esc(rel)}: não é arquivo regular")
        if info.st_size > limite:
            raise Erro(f"{esc(rel)}: acima de {limite} bytes")
        partes_lidas, total = [], 0
        while True:
            bloco = os.read(fd, 65536)
            if not bloco:
                break
            total += len(bloco)
            if total > limite:
                raise Erro(f"{esc(rel)}: acima de {limite} bytes")
            partes_lidas.append(bloco)
        return b"".join(partes_lidas)
    finally:
        os.close(fd)


def texto_utf8(rel, bruto):
    try:
        return bruto.decode("utf-8-sig")
    except UnicodeDecodeError as erro:
        raise Erro(f"{esc(rel)}: não é UTF-8 válido") from erro


def listar(raiz):
    """Arquivos regulares sob a raiz (relativos, com /), sem seguir symlink e sem pastas ignoradas."""
    arquivos = set()

    def falhar(erro):
        raise Erro(f"não foi possível listar: {esc(erro)}")

    for atual, pastas, nomes in os.walk(raiz, followlinks=False, onerror=falhar):
        pastas[:] = [p for p in pastas if not p.startswith(".") and p not in IGNORADOS]
        relativo = os.path.relpath(atual, raiz)
        for nome in nomes:
            caminho = os.path.join(atual, nome)
            try:
                info = os.lstat(caminho)
            except OSError as erro:
                raise Erro(f"não foi possível ler {esc(nome)}: {esc(erro)}") from erro
            if not stat.S_ISREG(info.st_mode):
                continue  # symlink e especiais: ignorados, nunca seguidos
            arquivos.add(nome if relativo == "." else f"{relativo.replace(os.sep, '/')}/{nome}")
            if len(arquivos) > LIMITE_ARQUIVOS:
                raise Erro(f"mais de {LIMITE_ARQUIVOS} arquivos na raiz")
    return arquivos


# --- Esquema -------------------------------------------------------------------------------------------

def sem_duplicadas(pares):
    dados = {}
    for chave, valor in pares:
        if chave in dados:
            raise Erro(f"chave JSON duplicada: {esc(chave)}")
        dados[chave] = valor
    return dados


def caminho_relativo(valor, onde, glob=False, ponto=False):
    if not isinstance(valor, str) or not valor:
        raise Erro(f"{onde}: caminho vazio ou não texto")
    if valor.startswith("/") or "\\" in valor or any(ord(c) < 32 or ord(c) == 127 for c in valor):
        raise Erro(f"{onde}: caminho absoluto, com \\ ou com controle: {esc(valor)}")
    partes = valor.split("/")
    if valor == "." and ponto:
        return valor
    if any(p in ("", ".", "..") for p in partes):
        raise Erro(f"{onde}: caminho com componente vazio, . ou ..: {esc(valor)}")
    if not glob and any(c in valor for c in "*?["):
        raise Erro(f"{onde}: glob não permitido: {esc(valor)}")
    return valor


def lista_de(valor, onde, **opcoes):
    if not isinstance(valor, list) or not valor:
        raise Erro(f"{onde}: lista não vazia esperada")
    return [caminho_relativo(v, onde, **opcoes) for v in valor]


def compilar_glob(glob):
    # Colchetes são literais no contrato. fnmatchcase interpreta apenas o componente.
    partes = []
    for parte in glob.split("/"):
        if parte != "**" or partes[-1:] != ["**"]:
            partes.append(parte.replace("[", "[[]"))
    return tuple(partes)


def casa_glob(glob, componentes):
    """Mantém as posições alcançáveis após cada componente, sem voltar etapas."""
    posicoes = {0}
    for indice, parte in enumerate(glob):
        if parte == "**":
            if indice == len(glob) - 1:
                return min(posicoes) < len(componentes)
            posicoes = range(min(posicoes), len(componentes) + 1)
        else:
            posicoes = {i + 1 for i in posicoes if i < len(componentes) and fnmatchcase(componentes[i], parte)}
            if not posicoes:
                return False
    return len(componentes) in posicoes


def carregar(raiz, bruto):
    if bruto is None:
        return None
    try:
        dados = json.loads(texto_utf8(RESTRICOES, bruto), object_pairs_hook=sem_duplicadas)
    except json.JSONDecodeError as erro:
        raise Erro(f"{RESTRICOES}: JSON inválido: {esc(erro)}") from erro
    if not isinstance(dados, dict) or set(dados) - CHAVES_TOPO or not {"versao", "regras"} <= set(dados):
        raise Erro(f"{RESTRICOES}: chaves esperadas versao, regras e raizes (opcional)")
    if type(dados["versao"]) is not int or dados["versao"] != 1:
        raise Erro(f"{RESTRICOES}: versao deve ser 1")
    raizes = dados.get("raizes", {})
    if not isinstance(raizes, dict) or set(raizes) - LINGUAGENS_RAIZ:
        raise Erro(f"{RESTRICOES}: raizes aceita só python e java")
    raizes = {ling: [("" if r == "." else r) for r in lista_de(raizes.get(ling, ["."]), f"raizes.{ling}",
                                                                   ponto=True)]
              for ling in LINGUAGENS_RAIZ}
    if not isinstance(dados["regras"], list) or not dados["regras"]:
        raise Erro(f"{RESTRICOES}: regras deve ser lista não vazia")
    regras, ids = [], set()
    for indice, item in enumerate(dados["regras"]):
        onde = f"regras[{indice}]"
        if not isinstance(item, dict) or set(item) - CHAVES_REGRA or not CHAVES_REGRA - {"excecoes"} <= set(item):
            raise Erro(f"{onde}: chaves esperadas id, fonte, de, nao_importa e excecoes")
        ident = item["id"]
        if not isinstance(ident, str) or not ID_REGRA.fullmatch(ident) or ident in ids:
            raise Erro(f"{onde}: id fora de RA-000 ou repetido: {esc(ident)}")
        ids.add(ident)
        fonte = caminho_relativo(item["fonte"], f"{ident}.fonte")
        if not (fonte.startswith("docs/") and fonte.endswith(".md")):
            raise Erro(f"{ident}.fonte: precisa ser .md sob docs/")
        conteudo = ler_regular(raiz, fonte, LIMITE_BYTES_ARQUIVO)
        if conteudo is None or ident not in texto_utf8(fonte, conteudo):
            raise Erro(f"{ident}.fonte: {esc(fonte)} ausente ou sem o texto {ident}")
        excecoes = item.get("excecoes", [])
        if not isinstance(excecoes, list):
            raise Erro(f"{ident}.excecoes: lista esperada")
        regras.append({"id": ident,
                       "de": [compilar_glob(g) for g in lista_de(item["de"], f"{ident}.de", glob=True)],
                       "nao_importa": [compilar_glob(g) for g in lista_de(item["nao_importa"],
                                                                          f"{ident}.nao_importa", glob=True)],
                       "excecoes": sorted({caminho_relativo(e, f"{ident}.excecoes") for e in excecoes})})
    return raizes, regras


def casa(globs, caminho):
    componentes = caminho.split("/")
    return any(casa_glob(g, componentes) for g in globs)


# --- Extração de imports -------------------------------------------------------------------------------

def juntar(base, rel):
    return f"{base}/{rel}" if base else rel


def modulo_python(arquivos, base, nome):
    caminho = juntar(base, nome.replace(".", "/")) if nome else base
    for candidato in (f"{caminho}.py", juntar(caminho, "__init__.py")):
        if candidato in arquivos:
            return candidato
    return None


def imports_python(origem, texto, arquivos, raizes):
    try:
        arvore = ast.parse(texto, filename=origem)
    except (SyntaxError, ValueError, RecursionError, MemoryError) as erro:
        raise Erro(f"{esc(origem)}: não foi possível analisar: {esc(type(erro).__name__)}") from erro
    pasta = posixpath.dirname(origem)
    achados = []
    for no in ast.walk(arvore):
        if isinstance(no, ast.Import):
            for alias in no.names:
                for raiz in raizes:
                    destino = modulo_python(arquivos, raiz, alias.name)
                    if destino:
                        achados.append((no.lineno, destino))
                        break
        elif isinstance(no, ast.ImportFrom):
            if no.level:
                partes = pasta.split("/") if pasta else []
                if no.level - 1 > len(partes):
                    continue  # acima da raiz
                bases = ["/".join(partes[:len(partes) - (no.level - 1)])]
            else:
                bases = raizes
            for base in bases:
                pacote = modulo_python(arquivos, base, no.module or "")
                submodulos = [modulo_python(arquivos, base, f"{no.module}.{a.name}" if no.module else a.name)
                              for a in no.names if a.name != "*"]
                destinos = [d for d in submodulos if d] or ([pacote] if pacote else [])
                if destinos:
                    achados.extend((no.lineno, d) for d in destinos)
                    break
    return achados


def resolver_js(arquivos, origem, especificador):
    if not (especificador in (".", "..") or especificador.startswith(("./", "../"))):
        return None  # pacote bare ou alias: fora da v1
    alvo = posixpath.normpath(posixpath.join(posixpath.dirname(origem), especificador))
    if alvo == ".." or alvo.startswith("../") or alvo == ".":
        return None
    candidatos = [alvo, *(alvo + e for e in EXT_JS), *(f"{alvo}/index{e}" for e in EXT_JS)]
    raiz, ext = posixpath.splitext(alvo)
    if ext in (".js", ".jsx", ".mjs", ".cjs"):
        candidatos += [raiz + e for e in (".ts", ".tsx")]
    return next((c for c in candidatos if c in arquivos), None)


def imports_js(origem, texto, arquivos):
    vistos = {}
    for padrao in JS_PADROES:
        for m in padrao.finditer(texto):
            posicao = m.start(2)
            if posicao not in vistos:
                destino = resolver_js(arquivos, origem, m.group(2))
                if destino:
                    vistos[posicao] = destino
    achados = []
    anterior, linha = 0, 1
    for posicao in sorted(vistos):
        linha += texto.count("\n", anterior, posicao)
        achados.append((linha, vistos[posicao]))
        anterior = posicao
    return achados


def imports_java(origem, texto, arquivos, raizes):
    achados = []
    anterior, linha = 0, 1
    for m in JAVA_IMPORT.finditer(texto):
        nomes = [n.strip() for n in m.group(2).split(".")]
        posicao = m.start(2)
        linha += texto.count("\n", anterior, posicao)
        anterior = posicao
        for raiz in raizes:
            destinos = []
            if m.group(3) and not m.group(1):
                pasta = juntar(raiz, "/".join(nomes)) + "/"
                destinos = sorted(a for a in arquivos if a.startswith(pasta) and a.endswith(".java")
                                  and "/" not in a[len(pasta):])
            else:
                for fim in range(len(nomes), 0, -1):  # membro estático e classe aninhada
                    candidato = juntar(raiz, "/".join(nomes[:fim])) + ".java"
                    if candidato in arquivos:
                        destinos = [candidato]
                        break
            if destinos:
                achados.extend((linha, d) for d in destinos)
                break
    return achados


def linguagem(caminho):
    return LINGUAGENS.get(posixpath.splitext(caminho)[1])


def extrair(origem, texto, arquivos, raizes):
    ling = linguagem(origem)
    if ling == "python":
        return imports_python(origem, texto, arquivos, raizes["python"])
    if ling == "java":
        return imports_java(origem, texto, arquivos, raizes["java"])
    return imports_js(origem, texto, arquivos)


# --- Verificação ---------------------------------------------------------------------------------------

def violacoes(regra, origem, imports):
    return [(linha, d) for linha, d in imports if d != origem and casa(regra["nao_importa"], d)]


def verificar(raiz, arquivos, raizes, regras):
    cache, achados = {}, []
    for regra in regras:
        origens = sorted(a for a in arquivos if linguagem(a) and casa(regra["de"], a))
        if not origens:
            raise Erro(f"{regra['id']}: de não casa com nenhum arquivo analisável")
        if not any(casa(regra["nao_importa"], arquivo) for arquivo in arquivos):
            raise Erro(f"{regra['id']}: nao_importa não casa com nenhum arquivo")
        violadas = set()
        for origem in origens:
            if origem not in cache:
                cache[origem] = extrair(origem, texto_utf8(origem, ler_regular(raiz, origem,
                                                                               LIMITE_BYTES_ARQUIVO)),
                                        arquivos, raizes)
            encontrados = violacoes(regra, origem, cache[origem])
            if encontrados:
                violadas.add(origem)
            if origem in regra["excecoes"]:
                continue
            achados += [f"{regra['id']} {esc(origem)}:{linha} importa {esc(d)}" for linha, d in encontrados]
        achados += [f"{regra['id']} exceção obsoleta: {esc(e)}" for e in regra["excecoes"] if e not in violadas]
    return achados


def semente(origem, destino, raizes):
    """Linha de import na linguagem da origem que resolve para o destino; None se não houver."""
    ling = linguagem(origem)
    if ling != linguagem(destino):
        return None
    if ling == "python":
        modulo = destino[:-len("/__init__.py")] if destino.endswith("/__init__.py") else destino[:-3]
        for raiz in raizes["python"]:
            prefixo = f"{raiz}/" if raiz else ""
            if modulo.startswith(prefixo) and modulo != raiz:
                nomes = modulo[len(prefixo):].split("/")
                if all(n.isidentifier() for n in nomes):
                    return f"import {'.'.join(nomes)}\n"
        pasta = posixpath.dirname(origem)
        partes = pasta.split("/") if pasta else []
        for subir in range(len(partes) + 1):
            base = "/".join(partes[:len(partes) - subir])
            prefixo = f"{base}/" if base else ""
            if modulo.startswith(prefixo) and modulo != base:
                nomes = modulo[len(prefixo):].split("/")
                if all(n.isidentifier() for n in nomes):
                    pacote, ultimo = ".".join(nomes[:-1]), nomes[-1]
                    return f"from {'.' * (subir + 1)}{pacote} import {ultimo}\n"
        return None
    if ling == "js":
        especificador = posixpath.relpath(destino, posixpath.dirname(origem) or ".")
        if not especificador.startswith("../"):
            especificador = "./" + especificador
        if "\n" in especificador or "'" in especificador or '"' in especificador:
            return None
        return f"import '{especificador}';\n"
    for raiz in raizes["java"]:
        prefixo = f"{raiz}/" if raiz else ""
        if destino.startswith(prefixo):
            nomes = destino[len(prefixo):-len(".java")].split("/")
            if all(IDENT_JAVA.fullmatch(n) for n in nomes):
                return f"import {'.'.join(nomes)};\n"
    return None


def semear(arquivos, raizes, regras):
    linhas, efetivas = [], True
    for regra in regras:
        origens = sorted(a for a in arquivos if linguagem(a) and casa(regra["de"], a)
                         and a not in regra["excecoes"])
        destinos = sorted(a for a in arquivos if casa(regra["nao_importa"], a))
        if not origens or not destinos:
            raise Erro(f"{regra['id']}: sem arquivo que case com de (fora das exceções) ou com nao_importa")
        origem = origens[0]
        destino = next((d for d in destinos if linguagem(d) == linguagem(origem) and d != origem), None)
        linha = semente(origem, destino, raizes) if destino else None
        if linha is None:
            raise Erro(f"{regra['id']}: sem import sintetizável de {esc(origem)} para nao_importa")
        if violacoes(regra, origem, extrair(origem, linha, arquivos, raizes)):
            linhas.append(f"{regra['id']} semeada: detectada")
        else:
            linhas.append(f"{regra['id']} sem efeito")
            efetivas = False
    return linhas, efetivas


def executar(args):
    raiz = os.path.realpath(args.raiz)
    if not os.path.isdir(raiz):
        raise Erro(f"raiz inexistente: {esc(args.raiz)}")
    carregado = carregar(raiz, ler_regular(raiz, RESTRICOES, LIMITE_RESTRICOES))
    if carregado is None:
        if args.se_existir:
            print(f"sem restrições declaradas ({RESTRICOES} ausente): nada a verificar")
            return 0
        raise Erro(f"{RESTRICOES} ausente (use --se-existir para tolerar)")
    raizes, regras = carregado
    arquivos = listar(raiz)
    if args.semear:
        linhas, efetivas = semear(arquivos, raizes, regras)
        print("\n".join(linhas))
        return 1 if efetivas else 0
    achados = verificar(raiz, arquivos, raizes, regras)
    if achados:
        print("\n".join(achados))
        print(f"{len(achados)} violação(ões) de fronteira")
        return 1
    print(f"{len(regras)} regra(s) verificada(s): sem violação")
    return 0


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__, allow_abbrev=False,
                                     formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("--raiz", required=True)
    parser.add_argument("--se-existir", action="store_true", help="Sem restricoes.json, sai com 0.")
    parser.add_argument("--semear", action="store_true", help="Prova em memória que cada regra tem efeito.")
    args = parser.parse_args(argv)
    try:
        return executar(args)
    except Exception as erro:  # fecha em falha: qualquer erro é 2, nunca "limpo"
        print(f"erro: {esc(erro)}", file=sys.stderr)
        return 2


if __name__ == "__main__":
    sys.exit(main())
