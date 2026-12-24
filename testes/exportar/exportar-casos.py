#!/usr/bin/env python3
"""Exporta para JSON os casos do Puck e do Puck IA que a Íris reescreveu em Go.

Quem dá a resposta certa é o código Python original; os testes em Go leem o mesmo JSON.
Uso: exportar-casos.py <raiz-do-puck> <raiz-do-puck-ia>
"""
import copy
import hashlib
import importlib.util
import itertools
import json
import sys
from pathlib import Path

PUCK, PUCK_IA = Path(sys.argv[1]).resolve(), Path(sys.argv[2]).resolve()
AQUI = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(PUCK_IA / "src"))


def carregar(nome, caminho):
    spec = importlib.util.spec_from_file_location(nome, caminho)
    modulo = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(modulo)
    return modulo


def gravar(destino, origem, casos):
    caminho = AQUI / destino
    caminho.parent.mkdir(parents=True, exist_ok=True)
    dados = {"origem": origem.name, "sha256": hashlib.sha256(origem.read_bytes()).hexdigest(), "casos": casos}
    # Um caso por linha, para o diff ficar legível.
    corpo = ",\n".join(json.dumps(c, ensure_ascii=False, sort_keys=True) for c in dados.pop("casos"))
    cabeca = json.dumps(dados, ensure_ascii=False)[:-1]
    caminho.write_text(f'{cabeca}, "casos": [\n{corpo}\n]}}\n', encoding="utf-8")
    print(f"{destino}: {len(casos)} casos")


def tentativas():
    from puck_ia.router import fallback as f
    from puck_ia.router.schemas import Provider
    p = list(Provider)
    casos = []
    historicos = [h for n in range(4) for h in itertools.product(p, repeat=n)]
    for historico in historicos:
        for pausas in ({}, {p[0]: 50}, {p[0]: 150}, {p[0]: 150, p[-1]: 150}):
            for parcial in (False, True):
                estado = f.RouteState(attempts=list(historico), cooldown_until=dict(pausas), partial_write=parcial)
                r = f.next_provider(p, estado, 100.0)
                casos.append({"candidatos": [x.value for x in p], "feitas": [x.value for x in historico],
                              "pausas": {k.value: v for k, v in pausas.items()}, "agora": 100, "parcial": parcial,
                              "espera": r.value if r else None})
    gravar("internal/rota/testdata/tentativas.json", PUCK_IA / "src/puck_ia/router/fallback.py", casos)


def segredos():
    from puck_ia import telemetry
    # Montados em tempo de execução para o gitleaks não confundir com credencial real.
    a = "a1B2" * 12
    textos = ["texto comum, sem segredo", "sk-" + a, "ghp_" + a, "github_pat_" + a, "Authorization: Bearer " + a,
              "basic " + a, "AK" + "IA" + "ABCD1234" * 2, "eyJ" + a + "." + a + "." + a, "AI" + "za" + a, "xoxb-" + a, "glpat-" + a,
              "antes -----BEGIN " + "PRIVATE KEY-----\nabc\n-----END " + "PRIVATE KEY----- depois",
              "-----BEGIN RSA " + "PRIVATE KEY-----\nsem fim", "postgres://ana:segredo@banco/x", "password=abc123 fim",
              'api_key: "um dois"', "SENHA_TOKEN%3Dvalor", "/home/ana/projeto", "/Users/ana", "/root/x", "C:\\Users\\ana\\x",
              "sk-curto", "a chave é secreta", "token:", "ação https://exemplo.com/caminho", "", "é" * 30 + " " + "sk-" + a]
    casos = [{"entrada": t, "espera": telemetry.sanitize_text(t, limit=10**6)} for t in textos]
    # O JSON versionado guarda as partes, não o texto pronto.
    for c in casos:
        c["entrada"] = [c["entrada"][i:i + 6] for i in range(0, len(c["entrada"]), 6)]
    gravar("internal/mascara/testdata/segredos.json", PUCK_IA / "src/puck_ia/telemetry.py", casos)


def custos():
    from puck_ia import pricing, usage
    tabela = """version: 1
moeda: USD
unidade: por_milhao_tokens
tabelas:
  - id: t2
    vigente_desde: 2026-12-01
    conferido_em: 2026-12-01
    fontes: {a: b}
    modelos:
      completo: {input: 2, output: 10, cache_read: 0.2, cache_write: 2.5}
      promocao: {input: 1, output: 1, valido_ate: 2026-12-10}
    fora_da_tabela: {fora: motivo}
  - id: t1
    vigente_desde: 2026-11-01
    conferido_em: 2026-11-01
    fontes: {a: b}
    modelos:
      completo: {input: 4, output: 20, cache_read: 0.4, cache_write: null}
"""
    arquivo = Path("/tmp/iris-precos.yaml")
    arquivo.write_text(tabela, encoding="utf-8")
    tabelas = pricing.load_table(arquivo)
    casos = []
    usos = list(itertools.product((None, 0, 1000), (None, 500), (None, 0, 300), (None, 0, 7)))
    for modelo, dia, u in itertools.product(("completo", "promocao", "fora", "nenhum"),
                                            ("2026-10-31", "2026-11-15", "2026-12-10", "2026-12-11"), usos):
        nomes = ("input_tokens", "output_tokens", "cache_read_tokens", "cache_write_tokens")
        uso = {**usage.missing(usage.BASIS["codex"]), **dict(zip(nomes, u))}
        if all(x is None for x in u):
            uso["status"] = "missing"
        else:
            uso["status"] = "partial" if u[0] is None or u[1] is None else "reported"
        r = pricing.attempt_cost(uso, modelo, dia + "T12:00:00+00:00", tabelas)
        casos.append({"modelo": modelo, "dia": dia, "uso": u, "usd": r["usd"], "situacao": r["status"]})
    gravar("internal/custo/testdata/custos.json", PUCK_IA / "src/puck_ia/pricing.py", casos)
    (AQUI / "internal/custo/testdata/tabela.yaml").write_text(tabela, encoding="utf-8")


def politica():
    """Traduz cada política TOML do gateway para a configuração da Íris, sem corrigir nada no caminho."""
    gw = carregar("gateway_config", PUCK / "agents/scripts/gateway-config.py")
    testes = carregar("test_gateway_config", PUCK / "agents/scripts/tests/test_gateway_config.py")
    com = testes.com
    variantes = {
        "base": com(),
        "provedor remoto": com(provedores__ollama__base_url="https://api.anthropic.com"),
        "rede local não é loopback": com(provedores__ollama__base_url="http://192.168.0.10:11434"),
        "nome que imita localhost": com(provedores__ollama__base_url="http://localhost.exemplo.com"),
        "127.0.0.2": com(provedores__ollama__base_url="http://127.0.0.2:11434"),
        "ipv6": com(provedores__ollama__base_url="http://[::1]:11434"),
        "api paga": com(apis_pagas=True),
        "chave no arquivo": com(provedores__ollama__api_key="chave-literal"),
        "chave_env com valor": com(provedores__vllm__chave_env="valor-colado-aqui"),
        "credencial na url": com(provedores__ollama__base_url="http://user:senha@127.0.0.1:11434"),
        "query na url": com(provedores__ollama__base_url="http://127.0.0.1:11434/?a=1"),
        "url sem http": com(provedores__ollama__base_url="ftp://127.0.0.1"),
        "campo desconhecido": com(roteamento_magico=True),
        "sem puck/local": com(aliases={"puck/leve": ["codigo-local"]}),
        "modelo inexistente": com(aliases={"puck/local": ["nao-existe"]}),
        "cadeia vazia": com(aliases={"puck/local": []}),
        "modelo repetido": com(aliases={"puck/local": ["codigo-local", "codigo-local"]}),
        "nome de modelo inválido": com(modelos={"codigo-local": {"provedor": "ollama", "modelo": "com espaço"}}, aliases={"puck/local": ["codigo-local"]}),
        "provedor não declarado": com(modelos={"codigo-local": {"provedor": "x", "modelo": "m"}}, aliases={"puck/local": ["codigo-local"]}),
        "versão errada": com(versao=2),
        "prazo inválido": com(timeout_s=0),
    }
    casos = []
    for nome, d in variantes.items():
        try:
            gw.validar(copy.deepcopy(d))
            ok = True
        except gw.ErroGateway:
            ok = False
        casos.append({"nome": nome, "config": traduzir(d), "valida": ok})
    gravar("internal/perfil/testdata/politica.json", PUCK / "agents/scripts/gateway-config.py", casos)


def traduzir(d):
    conhecidos = {"versao", "apis_pagas", "timeout_s", "provedores", "modelos", "aliases"}
    provedores = {}
    for n, p in d["provedores"].items():
        q = {k: v for k, v in p.items() if k not in ("tipo", "base_url")}
        provedores[n] = {**q, "url": p["base_url"]}
    r = {k: v for k, v in d.items() if k not in conhecidos}
    r.update(versao=d["versao"], somente_local=True, perfis_obrigatorios=["puck/local"], provedores=provedores,
             modelos={n: {"provedor": m["provedor"], "nome": m["modelo"], "janela": 8192} for n, m in d["modelos"].items()},
             perfis={a: {"prazo_total": f"{d.get('timeout_s', 600)}s", "saida_de_dados": "proibida", "cadeia": c,
                         "max_saida": 1000, "reserva": {"tipo": "erro"}} for a, c in d["aliases"].items()})
    if d.get("apis_pagas"):
        r["provedores"]["pago"] = {"url": "https://api.exemplo.com/v1", "chave_env": "CHAVE_PAGA"}
    return r


tentativas()
segredos()
custos()
politica()
