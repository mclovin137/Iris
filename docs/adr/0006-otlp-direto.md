# 0006. OTLP em JSON, sem o SDK do OpenTelemetry

Data: 24/12/2026 · Situação: proposta, vale até a revisão do dono

O Langfuse e os coletores aceitam OTLP/HTTP JSON. Os IDs saem do ID da chamada, então reenviar não duplica; o SDK gera IDs ao acaso. São cerca de 150 linhas e nenhuma dependência.

**Rever quando** for preciso propagar trace entre serviços.
