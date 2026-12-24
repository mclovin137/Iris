#!/usr/bin/env python3
"""Procura cor e fonte fora dos tokens e valida o contraste dos tokens (RNF11).

Uso: python3 design/verificar-visual.py [--raiz DIR] [--design DIR] [--sem-contraste]

- Varre .css .scss .sass .less inteiros e, em .html .htm .vue .svelte, só blocos <style> e atributos style.
- Cor fora dos tokens: hex (#abc, #abcd, #aabbcc, #aabbccdd) ou rgb/rgba/hsl/hsla/hwb/lab/lch/oklab/oklch/color()
  no valor de uma declaração. Nomes de cor (red) e CSS-in-JS (JSX/TSX) não são detectados.
- Fonte fora dos tokens: font-family/font sem var(--fonte-...) nem inherit/initial/unset/revert/revert-layer.
- Exceção auditável: linha com "verificar-visual: permitir".
- Ignora a pasta de design (fonte dos tokens), pastas ocultas, node_modules, venv, dist, build, vendor e coverage;
  não segue links simbólicos; pula arquivo acima de 2 MB.
- Contraste: contraste.py desta pasta sobre o tokens.css de --design.
Saída: 0 ok; 1 violação ou contraste reprovado; 2 erro de uso.
"""
import argparse
import importlib.util
import os
import re
import sys
import unicodedata
from pathlib import Path

AQUI = Path(__file__).resolve().parent
EXT_CSS = {".css", ".scss", ".sass", ".less"}
EXT_MARCACAO = {".html", ".htm", ".vue", ".svelte"}
PASTAS_IGNORADAS = {"node_modules", "venv", "dist", "build", "vendor", "coverage"}
MAX_ARQUIVOS = 20_000
MAX_BYTES = 2 * 1024 * 1024
MARCADOR = "verificar-visual: permitir"
FONTE_OK = {"inherit", "initial", "unset", "revert", "revert-layer"}

# Strings ficam intactas (um "/*" dentro delas não abre comentário); comentários viram espaços.
RE_COMENTARIO = re.compile(r"""("(?:\\.|[^"\\\n])*"|'(?:\\.|[^'\\\n])*')|/\*.*?\*/""", re.S)
# Em SCSS/Sass/Less, "//" também comenta até o fim da linha; strings e url(...) ficam intactas.
RE_COMENTARIO_LINHA = re.compile(
    r"""("(?:\\.|[^"\\\n])*"|'(?:\\.|[^'\\\n])*'|\b(?i:url)\([^)\n]*\))|/\*.*?\*/|(?<![:(])//[^\n]*""", re.S)
EXT_COMENTARIO_LINHA = {".scss", ".sass", ".less"}
RE_IMPORTANT = re.compile(r"\s*!\s*important\s*$", re.I)
RE_DECLARACAO = re.compile(r"([-\w]+)\s*:\s*([^;{}]+?)\s*(?=[;}]|$)", re.S)
RE_COR = re.compile(
    r"(?<![\w&])#(?:[0-9a-fA-F]{8}|[0-9a-fA-F]{6}|[0-9a-fA-F]{3,4})(?![\w-])"
    r"|\b(?:rgba?|hsla?|hwb|lab|lch|oklab|oklch|color)\(", re.I)
RE_URL = re.compile(r"url\([^)]*\)", re.I)
RE_STYLE_BLOCO = re.compile(r"<style\b[^>]*>(.*?)</style\s*>", re.S | re.I)
RE_STYLE_ATTR = re.compile(r"""\sstyle\s*=\s*(?:"([^"]*)"|'([^']*)')""", re.I)


def limpo(texto, limite=80):
    """Remove controle (C0/C1) e formatação (bidi, zero-width) antes de imprimir."""
    saida = "".join("?" if unicodedata.category(c) in ("Cc", "Cf") else c for c in texto)
    return saida if len(saida) <= limite else saida[: limite - 1] + "…"


def sem_comentarios(texto, sufixo=".css"):
    """Troca comentários por espaços, preservando strings, quebras de linha e posições."""
    regex = RE_COMENTARIO_LINHA if sufixo in EXT_COMENTARIO_LINHA else RE_COMENTARIO
    return regex.sub(lambda m: m.group(0) if m.group(1) else re.sub(r"[^\n]", " ", m.group(0)), texto)


def trecho(prop, valor, inicio, limite=80):
    """`prop: valor` em uma linha; se não couber, começa perto do ponto da violação."""
    texto = " ".join(valor.split())
    if inicio and len(prop) + 2 + len(texto) > limite:
        recuo = max(0, inicio - 10)
        texto = "…" + " ".join(valor[recuo:].split())
    return f"{prop}: {texto}"


def trechos_css(texto, sufixo):
    """[(deslocamento, css)] a examinar no arquivo."""
    if sufixo in EXT_CSS:
        return [(0, texto)]
    trechos = [(m.start(1), m.group(1)) for m in RE_STYLE_BLOCO.finditer(texto)]
    for m in RE_STYLE_ATTR.finditer(texto):
        g = 1 if m.group(1) is not None else 2
        trechos.append((m.start(g), m.group(g)))
    return trechos


def examinar(texto, sufixo):
    """[(linha, tipo, trecho, permitida)] das declarações fora dos tokens."""
    achados = []
    linhas = texto.split("\n")  # mesma contagem de linhas usada abaixo (só "\n")
    for base, css in trechos_css(texto, sufixo):
        css = sem_comentarios(css, sufixo)
        for m in RE_DECLARACAO.finditer(css):
            prop, valor = m.group(1).lower(), m.group(2)
            tipos = []
            cor = RE_COR.search(RE_URL.sub(lambda u: " " * len(u.group(0)), valor))
            if cor:
                tipos.append("cor fora dos tokens")
            if prop in ("font-family", "font"):
                v = RE_IMPORTANT.sub("", valor).strip().lower()
                if "var(--fonte-" not in v and v not in FONTE_OK:
                    tipos.append("fonte fora dos tokens")
            if not tipos:
                continue
            pos = base + m.start()
            n = texto.count("\n", 0, pos) + 1
            linha_txt = linhas[n - 1] if n - 1 < len(linhas) else ""
            permitida = MARCADOR in linha_txt
            for tipo in tipos:
                inicio = cor.start() if cor and tipo.startswith("cor") else 0
                achados.append((n, tipo, trecho(prop, valor, inicio), permitida))
    return achados


def candidatos(raiz, design):
    """Arquivos a varrer, sem seguir links e sem as pastas ignoradas."""
    for atual, pastas, arquivos in os.walk(raiz, followlinks=False):
        a = Path(atual)
        pastas[:] = sorted(
            p for p in pastas
            if not p.startswith(".") and p not in PASTAS_IGNORADAS
            and not (a / p).is_symlink() and (a / p).resolve() != design)
        for nome in sorted(arquivos):
            caminho = a / nome
            if caminho.suffix.lower() in EXT_CSS | EXT_MARCACAO and not caminho.is_symlink():
                yield caminho


def carregar_contraste():
    sys.dont_write_bytecode = True  # não deixar __pycache__ na pasta de design do projeto
    spec = importlib.util.spec_from_file_location("contraste_puck", AQUI / "contraste.py")
    mod = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(mod)
    return mod


def verificar_contraste(css):
    mod = carregar_contraste()
    resultados, erros = mod.verificar(mod.ler_temas(css))
    falhas = [f"contraste: tema {r[0]} {r[1]}: {r[2]} = {r[5]:.2f} < {r[6]}" for r in resultados if r[5] < r[6]]
    return falhas + [f"contraste: {e}" for e in erros], len(resultados)


def main(argv=None):
    ap = argparse.ArgumentParser(description="Cor e fonte fora dos tokens e contraste WCAG AA dos tokens.")
    ap.add_argument("--raiz", default=".", help="raiz do projeto (padrão: diretório atual)")
    ap.add_argument("--design", default=str(AQUI), help="pasta com tokens.css (padrão: a deste script)")
    ap.add_argument("--sem-contraste", action="store_true", help="não valida o contraste dos tokens")
    a = ap.parse_args(argv)

    raiz, design = Path(a.raiz), Path(a.design)
    if not raiz.is_dir():
        print(f"erro: raiz inexistente: {limpo(str(raiz), 200)}", file=sys.stderr)
        return 2
    tokens = design / "tokens.css"
    if not tokens.is_file():
        print(f"erro: tokens.css ausente em {limpo(str(design), 200)}", file=sys.stderr)
        return 2
    raiz, design = raiz.resolve(), design.resolve()

    violacoes, permitidas, pulados, total = [], 0, 0, 0
    for caminho in candidatos(raiz, design):
        total += 1
        if total > MAX_ARQUIVOS:
            print(f"erro: mais de {MAX_ARQUIVOS} arquivos candidatos; restrinja --raiz", file=sys.stderr)
            return 2
        try:
            if caminho.stat().st_size > MAX_BYTES:
                pulados += 1
                continue
            texto = caminho.read_text(encoding="utf-8", errors="replace")
        except OSError:
            pulados += 1
            continue
        rel = caminho.relative_to(raiz).as_posix()
        for n, tipo, trecho, permitida in examinar(texto, caminho.suffix.lower()):
            if permitida:
                permitidas += 1
            else:
                violacoes.append(f"{limpo(rel, 200)}:{n}: {tipo}: {limpo(trecho)}")

    contraste, pares = [], 0
    if not a.sem_contraste:
        try:
            css_tokens = tokens.read_text(encoding="utf-8")
        except (OSError, UnicodeDecodeError) as e:
            print(f"erro: tokens.css ilegível em {limpo(str(design), 200)}: {limpo(type(e).__name__)}",
                  file=sys.stderr)
            return 2
        try:
            contraste, pares = verificar_contraste(css_tokens)
        except Exception as e:
            print(f"erro: verificação de contraste falhou em contraste.py: {limpo(type(e).__name__)}",
                  file=sys.stderr)
            return 2
    for v in violacoes + contraste:
        print(v)
    resumo = f"{total} arquivos, {len(violacoes)} violações, {permitidas} permitida(s), {pulados} pulado(s)"
    resumo += ", contraste não verificado" if a.sem_contraste else f", {pares} pares de contraste, {len(contraste)} falha(s)"
    print(resumo)
    return 1 if (violacoes or contraste) else 0


if __name__ == "__main__":
    sys.exit(main())
