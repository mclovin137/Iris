# Template de design

Padrão visual para projetos novos: tokens, base, componentes e animações em CSS/JS puro, sem build nem dependências. Leia [PADRAO-VISUAL.md](PADRAO-VISUAL.md) (princípios, movimento, checklist, adoção).

| Arquivo | Função |
| --- | --- |
| `tokens.css` | Cores dos 5 temas (`[data-tema]`, claro/escuro via `light-dark()`), tipografia fluida, espaço, raios, sombras, durações e easings |
| `base.css` | Reset leve, foco visível, utilitários e `prefers-reduced-motion` |
| `animacoes.css` | Keyframes e utilitários (entrada, revelar ao rolar, view-transition) |
| `componentes.css` / `componentes.js` | 17 componentes e comportamento mínimo (tema, toast, validação, modal, abas, palette Ctrl/⌘+K, stepper) |
| `exemplo/index.html` | Demonstração navegável; trocar tema/modo; capturas em `exemplo/capturas/` |
| `contraste.py` | Valida WCAG AA de todos os pares, temas e modos; falha com código 1 |
| `verificar-visual.py` | Na raiz do projeto, aponta cor e fonte fora dos tokens e roda o `contraste.py`. Sai com 0 em caso de sucesso, 1 em caso de violação e 2 em caso de erro de uso ou de execução. O código 2 inclui `tokens.css` ausente ou ilegível e falha ao carregar ou executar `contraste.py`. |

Uso: `python3 contraste.py` (após editar cores) e abrir `exemplo/index.html`. No projeto: `python3 -I design/verificar-visual.py` (na raiz). Testes: `agents/scripts/tests/test_design_tokens.py` e `test_verificar_visual.py`.

`verificar-visual.py` varre `.css .scss .sass .less` e, em `.html .htm .vue .svelte`, só `<style>` e `style="..."`. Cor fora dos tokens é hex ou `rgb()`/`hsl()`/`hwb()`/`lab()`/`lch()`/`oklab()`/`oklch()`/`color()` no valor de uma declaração (fragmento em `url()` não conta); fonte fora dos tokens é `font-family`/`font` sem `var(--fonte-...)`. Ignora esta pasta, pastas ocultas, `node_modules`, `venv`, `dist`, `build`, `vendor` e `coverage`, não segue links e pula arquivo acima de 2 MB. Exceção: `verificar-visual: permitir` na linha. Não detecta nomes de cor (`red`), CSS-in-JS (JSX/TSX), `style=` sem aspas nem cor colada a uma palavra (`solid#fff`), e não captura páginas. Em declaração de várias linhas, o marcador vale na linha da propriedade. Em arquivos `.scss`/`.sass`/`.less`, `//` é comentário; em CSS e em `<style lang="scss">` de Vue/Svelte, não (a regra vale pela extensão do arquivo). Em SCSS inválido, `url(` sem `)` na mesma linha faz o `//` seguinte valer como comentário e esconde o resto da linha.

Temas: 1 Musgo, 2 Oceano, 3 Areia, 4 Grafite, 5 Argila. A identidade da marca do projeto troca só as cores dos tokens; o resto é reutilizado.
