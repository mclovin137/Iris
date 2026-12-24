# 0003. Disjuntor, filas, cota do minuto e cache em memória

Data: 24/12/2026 · Situação: proposta, vale até a revisão do dono

Uma instância basta, e assim não há Valkey para manter. A cota do mês fica no banco e é lida ao subir. Reiniciar zera o disjuntor e o cache.

**Rever quando** houver duas instâncias: cota e filas precisam sair da memória antes.
