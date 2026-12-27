#!/usr/bin/env python3
"""Confere o que é mecânico no contrato de back-end (docs/padrao-backend.md). Só biblioteca padrão.

Uso: verificar-padroes.py [--raiz .] [--se-existir]
Saída: 0 limpo, 1 violação ou exceção obsoleta, 2 configuração inválida. Nunca executa código do projeto.

Lê docs/arquitetura/padroes.json:
  {"versao": 1, "java": ["src/main/java"], "go": [], "migracoes": ["src/main/resources/db/migration"],
   "openapi": ["docs/api/openapi.json"], "prefixo": {"valor": "/api/v1", "arquivo": "src/main/resources/application.properties"},
   "rotas_livres": ["/health"], "pastas_livres": ["comum", "configuracao"],
   "excecoes": [{"regra": "BE-08", "alvo": "UfREST.listar", "motivo": "27 linhas fixas"}]}
Obrigatórios: versao, openapi e java ou go. `prefixo` vale quando o framework acrescenta o caminho por
configuração; o valor precisa estar no arquivo citado.
Limites: Java e Go são lidos por expressão regular; rota montada em tempo de execução não é vista.
"""
from __future__ import annotations

import argparse
import json
import re
import sys
from pathlib import Path

CONFIG = "docs/arquitetura/padroes.json"
CHAVES = {"versao", "java", "go", "migracoes", "openapi", "prefixo", "rotas_livres", "pastas_livres", "excecoes"}
SUFIXOS = {
    "rest": ("REST", "Controller", "Resource"), "actor": ("Actor", "ActorFactory"),
    "service": ("Service", "Factory"), "dao": ("DAO",), "builder": ("Builder",),
    "helper": ("Helper",), "dto": ("DTO",),
}
FUNCOES = {*SUFIXOS, "rotina", "integracao", "dominio"}
VERSAO = re.compile(r"^/api/v[1-9][0-9]*(/|$)")
VERBOS = {"GetMapping": "get", "PostMapping": "post", "PutMapping": "put", "DeleteMapping": "delete",
          "PatchMapping": "patch"}
TIPO = re.compile(r"^(?:(?:public|abstract|final|sealed|non-sealed|strictfp)\s+)*(class|interface|record|enum|@interface)"
                  r"\s+(\w+)", re.M)
TEXTO = r'"([^"\n]*)"'


class Erro(Exception):
    pass


def sem_comentarios(texto: str) -> str:
    """Troca comentários por espaço e preserva as linhas; texto entre aspas fica como está."""
    padrao = re.compile(r'"""[\s\S]*?"""|"(?:\\.|[^"\\\n])*"|`[^`]*`|//[^\n]*|/\*[\s\S]*?\*/')
    return padrao.sub(lambda m: re.sub(r"[^\n]", " ", m[0]) if m[0].startswith("/") else m[0], texto)


def carregar(raiz: Path) -> dict | None:
    caminho = raiz / CONFIG
    if not caminho.is_file():
        return None
    try:
        cfg = json.loads(caminho.read_text(encoding="utf-8"))
    except ValueError as erro:
        raise Erro(f"{CONFIG}: JSON inválido: {erro}") from erro
    if not isinstance(cfg, dict) or set(cfg) - CHAVES or cfg.get("versao") != 1:
        raise Erro(f"{CONFIG}: versao 1 e só as chaves {', '.join(sorted(CHAVES))}")
    if not cfg.get("openapi") or not (cfg.get("java") or cfg.get("go")):
        raise Erro(f"{CONFIG}: openapi e java ou go são obrigatórios")
    for chave in ("java", "go", "migracoes", "openapi", "rotas_livres", "pastas_livres"):
        valor = cfg.setdefault(chave, [])
        if not isinstance(valor, list) or not all(isinstance(v, str) and v for v in valor):
            raise Erro(f"{CONFIG}: {chave} deve ser lista de textos")
        if chave in ("java", "go", "migracoes", "openapi"):
            for v in valor:
                if v.startswith("/") or ".." in Path(v).parts or not (raiz / v).exists():
                    raise Erro(f"{CONFIG}: {chave}: caminho ausente ou fora da raiz: {v}")
    vistos = set()
    for item in cfg.setdefault("excecoes", []):
        if not isinstance(item, dict) or set(item) != {"regra", "alvo", "motivo"} or not all(
                isinstance(v, str) and v.strip() for v in item.values()):
            raise Erro(f"{CONFIG}: exceção pede regra, alvo e motivo")
        if (item["regra"], item["alvo"]) in vistos:
            raise Erro(f"{CONFIG}: exceção repetida: {item['regra']} {item['alvo']}")
        vistos.add((item["regra"], item["alvo"]))
    prefixo = cfg.get("prefixo")
    if prefixo is not None:
        if not isinstance(prefixo, dict) or set(prefixo) != {"valor", "arquivo"}:
            raise Erro(f"{CONFIG}: prefixo pede valor e arquivo")
        origem = raiz / prefixo["arquivo"]
        if not origem.is_file() or prefixo["valor"] not in origem.read_text(encoding="utf-8"):
            raise Erro(f"{CONFIG}: prefixo não encontrado em {prefixo['arquivo']}")
    return cfg


def juntar(*partes: str) -> str:
    return "/" + "/".join(p.strip("/") for p in partes if p.strip("/"))


def normal(rota: str) -> str:
    return re.sub(r"\{[^}]*\}", "{}", rota.rstrip("/") or "/")


def caminho_anotado(bloco: str, nome: str) -> str | None:
    """Caminho da anotação; texto vazio quando ela existe sem caminho; None quando não existe."""
    m = re.search(rf"@{nome}\b(?:\s*\(((?:[^()\"]|\"[^\"]*\")*)\))?", bloco)
    if not m:
        return None
    dentro = m[1] or ""
    achado = re.search(rf"(?:\b(?:path|value)\s*=\s*\{{?\s*|^\s*\{{?\s*){TEXTO}", dentro)
    return achado[1] if achado else ""


def metodos_rest(texto: str):
    """(verbo, caminho, tipo de retorno, nome) de cada método HTTP de uma classe REST em Java."""
    corpo = TIPO.search(texto)
    if not corpo:
        return
    base = caminho_anotado(texto[:corpo.start()], "RequestMapping")
    if base is None:
        base = caminho_anotado(texto[:corpo.start()], "Path")
    padrao = re.compile(r"((?:@\w+(?:\s*\((?:[^()\"]|\"[^\"]*\")*\))?\s*)+)"
                        r"(?:(?:public|protected|private|static|final)\s+)*([\w.]+(?:\s*<[^;{}()]*>)?(?:\[\])?)\s+(\w+)\s*\(")
    for m in padrao.finditer(texto, corpo.end()):
        for anotacao, verbo in VERBOS.items():
            caminho = caminho_anotado(m[1], anotacao)
            if caminho is not None:
                yield verbo, juntar(base or "", caminho), m[2], m[3]
        jax = re.search(r"@(GET|POST|PUT|DELETE|PATCH)\b", m[1])
        if jax:
            yield jax[1].lower(), juntar(base or "", caminho_anotado(m[1], "Path") or ""), m[2], m[3]


def conferir_java(raiz: Path, cfg: dict, achados: list, rotas: list) -> None:
    fontes = {}
    for pasta in cfg["java"]:
        for f in sorted((raiz / pasta).rglob("*.java")):
            if f.name not in ("package-info.java", "module-info.java"):
                fontes[f] = sem_comentarios(f.read_text(encoding="utf-8"))
    if not fontes:
        raise Erro("nenhum arquivo Java encontrado: verificação sem alcance")
    enums = {f.stem for f, t in fontes.items() if (m := TIPO.search(t)) and m[1] == "enum"}
    nomes = {f.stem for f in fontes}
    for f, texto in fontes.items():
        rel, nome = f.relative_to(raiz).as_posix(), f.stem
        partes = f.relative_to(raiz).parts[:-1]
        funcao = next((p for p in reversed(partes) if p in FUNCOES), None)
        tipo = TIPO.search(texto)
        especie = tipo[1] if tipo else "class"
        if funcao is None and not set(partes) & set(cfg["pastas_livres"]) and "@SpringBootApplication" not in texto:
            achados.append(("BE-01", nome, f"{rel}: fora das pastas de função"))
        if funcao in SUFIXOS and not nome.endswith(SUFIXOS[funcao]):
            achados.append(("BE-02", nome, f"{rel}: em {funcao}, o nome termina em {' ou '.join(SUFIXOS[funcao])}"))
        if especie == "interface" and not re.match(r"I[A-Z]", nome) and not re.search(r"\bsealed\s+interface", texto):
            achados.append(("BE-03", nome, f"{rel}: interface sem prefixo I"))
        if especie == "class" and nome.endswith("DAO"):
            contratos = re.search(r"\bimplements\s+([^{]+)", texto)
            if not contratos or not re.search(r"\bI[A-Z]\w*DAO\b", contratos[1]):
                achados.append(("BE-03", nome, f"{rel}: DAO sem interface I...DAO"))
        if funcao != "rest":
            continue
        for m in re.finditer(r"^import\s+(?:static\s+)?[\w.]*\.dominio\.(?:[\w]+\.)*(\w+|\*)\s*;", texto, re.M):
            if m[1] not in enums and (m[1] in nomes or m[1] == "*"):
                achados.append(("BE-05", nome, f"{rel}: a borda importa {m[1]} do domínio"))
        for verbo, rota, retorno, metodo in metodos_rest(texto):
            rotas.append((verbo, rota, rel))
            if verbo == "get" and re.search(r"\b(List|Set|Collection|Iterable)\s*<", retorno):
                achados.append(("BE-08", f"{nome}.{metodo}", f"{rel}: listagem sem página"))


def conferir_go(raiz: Path, cfg: dict, rotas: list) -> None:
    padrao = re.compile(r'\.Handle(?:Func)?\(\s*"(?:(GET|POST|PUT|DELETE|PATCH) )?(/[^"]*)"')
    for pasta in cfg["go"]:
        for f in sorted((raiz / pasta).rglob("*.go")):
            if not f.name.endswith("_test.go"):
                for verbo, rota in padrao.findall(sem_comentarios(f.read_text(encoding="utf-8"))):
                    rotas.append((verbo.lower(), rota, f.relative_to(raiz).as_posix()))


def conferir_rotas(raiz: Path, cfg: dict, achados: list, rotas: list) -> None:
    contrato = set()
    for arquivo in cfg["openapi"]:
        try:
            doc = json.loads((raiz / arquivo).read_text(encoding="utf-8"))
            caminhos = doc["paths"]
            contrato |= {(v, normal(c)) for c, ops in caminhos.items() for v in ops}
        except (ValueError, KeyError, TypeError, AttributeError) as erro:
            raise Erro(f"{arquivo}: OpenAPI em JSON inválido") from erro
    if not rotas:
        raise Erro("nenhuma rota encontrada: verificação sem alcance")
    prefixo = (cfg.get("prefixo") or {}).get("valor", "")
    livres = [r.rstrip("/") for r in cfg["rotas_livres"]]
    for verbo, rota, rel in rotas:
        completa = rota if VERSAO.match(rota) else juntar(prefixo, rota)
        if any(rota == l or rota.startswith(l + "/") for l in livres):
            continue
        if not VERSAO.match(completa):
            achados.append(("BE-06", rota, f"{rel}: rota {rota} sem /api/vN"))
        elif not any(c == normal(completa) and verbo in ("", v) for v, c in contrato):
            achados.append(("BE-07", f"{verbo} {completa}", f"{rel}: {verbo.upper()} {completa} fora do OpenAPI"))


def conferir_indices(raiz: Path, cfg: dict, achados: list) -> None:
    tabelas, indices, fks = set(), {}, []
    limpo = lambda n: n.replace('"', "").split(".")[-1].lower()
    for pasta in cfg["migracoes"]:
        def ordem(f):
            return [int(p) if p.isdigit() else p for p in re.split(r"(\d+)", f.name)]
        for f in sorted((raiz / pasta).rglob("*.sql"), key=ordem):
            sql = re.sub(r"--[^\n]*|/\*[\s\S]*?\*/", "", f.read_text(encoding="utf-8"))
            for m in re.finditer(r"create\s+table\s+(?:if\s+not\s+exists\s+)?([\w.\"]+)\s*\(([\s\S]*?)\)\s*;", sql, re.I):
                tabela = limpo(m[1])
                tabelas.add(tabela)
                for linha in re.split(r",\s*\n", m[2]):
                    chave = re.match(r"\s*(?:constraint\s+\w+\s+)?(primary\s+key|unique|foreign\s+key)\s*\(\s*\"?(\w+)", linha, re.I)
                    coluna = re.match(r"\s*\"?(\w+)\"?\s", linha)
                    if chave and not chave[1].lower().startswith("foreign"):
                        indices.setdefault(tabela, set()).add(chave[2].lower())
                    elif chave:
                        fks.append((tabela, chave[2].lower()))
                    elif coluna:
                        if re.search(r"\breferences\b", linha, re.I):
                            fks.append((tabela, coluna[1].lower()))
                        if re.search(r"\b(primary\s+key|unique)\b", linha, re.I):
                            indices.setdefault(tabela, set()).add(coluna[1].lower())
            for m in re.finditer(r"alter\s+table\s+(?:only\s+)?([\w.\"]+)([\s\S]*?);", sql, re.I):
                for c in re.finditer(r"foreign\s+key\s*\(\s*\"?(\w+)|add\s+column\s+(?:if\s+not\s+exists\s+)?\"?(\w+)\"?[^,;]*?\breferences\b", m[2], re.I):
                    fks.append((limpo(m[1]), (c[1] or c[2]).lower()))
            for m in re.finditer(r"create\s+(?:unique\s+)?index\s+(?:concurrently\s+)?(?:if\s+not\s+exists\s+)?[\w\"]*\s*on\s+"
                                 r"(?:only\s+)?([\w.\"]+)\s*(?:using\s+\w+\s*)?\(\s*\"?(\w+)", sql, re.I):
                indices.setdefault(limpo(m[1]), set()).add(m[2].lower())
            for m in re.finditer(r"drop\s+table\s+(?:if\s+exists\s+)?([^;]+);", sql, re.I):
                for t in m[1].split(","):
                    tabelas.discard(limpo(t.split()[0]))
    for tabela, coluna in dict.fromkeys(fks):
        if tabela in tabelas and coluna not in indices.get(tabela, ()):
            achados.append(("BE-09", f"{tabela}.{coluna}", f"FK {tabela}.{coluna} sem índice"))


def tem_backend(raiz: Path) -> bool:
    """Rota HTTP em código Java ou Go de produção."""
    padrao = re.compile(r"@RestController\b|@Path\(|\.HandleFunc\(")
    ignorar = {"node_modules", "vendor", "target", "test", "tests", "testes"}
    for f in [*raiz.rglob("*.java"), *raiz.rglob("*.go")]:
        partes = f.relative_to(raiz).parts
        if ignorar & set(partes) or any(p.startswith(".") for p in partes) or f.name.endswith("_test.go"):
            continue
        if padrao.search(sem_comentarios(f.read_text(encoding="utf-8", errors="replace"))):
            return True
    return False


def verificar(raiz: Path, cfg: dict) -> list[str]:
    achados, rotas = [], []
    if cfg["java"]:
        conferir_java(raiz, cfg, achados, rotas)
    conferir_go(raiz, cfg, rotas)
    conferir_rotas(raiz, cfg, achados, rotas)
    conferir_indices(raiz, cfg, achados)
    excecoes = {(e["regra"], e["alvo"]) for e in cfg["excecoes"]}
    usadas = {(r, a) for r, a, _ in achados} & excecoes
    saida = [f"{r} {msg}" for r, a, msg in achados if (r, a) not in excecoes]
    return saida + [f"{r} exceção obsoleta: {a}" for r, a in sorted(excecoes - usadas)]


def main() -> int:
    ap = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    ap.add_argument("--raiz", type=Path, default=Path("."))
    ap.add_argument("--se-existir", action="store_true", help=f"sem {CONFIG}, passa só se não houver back-end Java ou Go")
    a = ap.parse_args()
    try:
        cfg = carregar(a.raiz)
        if cfg is None:
            if a.se_existir and not tem_backend(a.raiz):
                print("sem back-end Java ou Go: nada a conferir")
                return 0
            print(f"{CONFIG} ausente", file=sys.stderr)
            return 1 if a.se_existir else 2
        achados = verificar(a.raiz, cfg)
    except (Erro, OSError, UnicodeDecodeError) as erro:
        print(f"ERRO: {erro}", file=sys.stderr)
        return 2
    print("\n".join(achados) or "contrato de back-end respeitado")
    return 1 if achados else 0


if __name__ == "__main__":
    sys.exit(main())
