# OPE-39 — ETA estimado com âncoras oficiais

Implementação Laravel genérica, sem IDs de linha/veículo fixos, HTTP, cache novo,
escrita de dados ou mudança de matching. Nenhum teste/build/runtime foi executado.

## Fluxo e confiança

`VehicleProgressService` mantém o enriquecimento oficial existente e chama
`AnchoredEtaEstimator` separadamente para cada veículo. O componente recebe o
mesmo snapshot, instante de avaliação e pattern confirmado/publicado. Não recebe
geometrias nem recalcula distâncias: usa distance_remaining_m ao longo do shape.
O cache continua sendo lido uma vez por requisição elegível.

Exige match_status matched e coincidência exata de feed, pattern e direção GTFS.
Cada âncora disponível deve ter source sptrans e CP; é revalidada usando
OfficialPredictionEta contra CL, SL e prefixo do veículo atual. Isso reaproveita
frescor semântico, unicidade da previsão e interpretação de hr/t/ta. Segundos,
chegada e captura precisam coincidir com a previsão validada naquele instante.
Não usa ETA estimado como nova âncora nem usa apenas minutos já arredondados.

Distâncias devem ser finitas, não negativas e não decrescentes; sequências devem
ser crescentes e IDs de parada não podem se repetir. CPs oficiais duplicados,
âncoras fora de ordem temporal ou com distância igual são recusados. Preservam-se
ETAs oficiais e indisponibilidades quando não é seguro calcular.

## Fase 1 — entre duas âncoras

Ativa por padrão em config/gtfs.php, eta_interpolation:

- enabled=true;
- max_gap_m=2000;
- max_gap_seconds=600.

Somente paradas estritamente entre as distâncias das duas âncoras adjacentes são
preenchidas. Calcula segundos por interpolação linear, arredonda segundos para
cima e depois minutos com ceil(segundos/60). Intervalos acima dos limites são
ignorados. Não extrapola depois da última âncora nem altera estados de passagem.

## Fase 2 — antes da primeira âncora, opt-in

Implementada, **desabilitada por padrão**: before_first_enabled=false.
Após validação manual, pode ser habilitada no mesmo bloco de configuração.
Default de limites:

- GPS com idade de 0–20 s e diferença até 20 s da captura da primeira âncora;
- primeira âncora até 1.500 m e 300 s;
- velocidade média implícita distância/segundos entre 1 e 15 m/s.

Para parada anterior elegível, calcula segundos = segundos_âncora ×
distância_parada/distância_âncora. Não usa velocidade fixa. Exige distância
positiva e anterior à âncora; sem âncora confiável não há estimativa. Isso é uma
hipótese de ritmo médio, não comprovação de trânsito, parada ou permanência.

O snapshot histórico [64,739,1125,1494,1866,2380,2771] m e âncoras [3,5,7,9,10]
min a partir de 1125 m é usado com horários sintéticos datados nos testes. Com
fase 2 habilitada e GPS compatível, os valores esperados das duas primeiras
paradas são 1 e 2 min. Com a configuração padrão, continuam indisponíveis, pois
ficam antes da primeira âncora. Não são previsões atuais nem testes aprovados.

## Contrato aditivo

Exemplo estrutural de uma parada interpolada, sem alegar observação real:

```json
{
  "stop_id": "fixture-intermediate",
  "distance_remaining_m": 200,
  "eta_minutes": 3,
  "eta_status": "estimated",
  "eta": {
    "status": "estimated",
    "source": "sptrans_anchored_distance",
    "reason": null,
    "reference_stop_code": null,
    "eta_seconds": 180,
    "eta_minutes": 3,
    "observed_at": null,
    "method": "linear_between_official_anchors"
  }
}
```

O objeto real também inclui predicted_arrival_at estimado, estimated_at e anchors
com stop_id, sequência, CP, distância, segundos e captura das âncoras. Captura
oficial não é reutilizada como se a estimativa fosse outra observação SPTrans.
Método da fase 2: bounded_before_first_official_anchor. Previsões oficiais
continuam status available/source sptrans, preservadas integralmente.

ETA do veículo/next_stop só muda para estimativa da ocorrência exata seguinte
(ID e sequência); distância e demais campos continuam iguais. Não escolher outra
parada só porque ela tem ETA. Preview, stale, ambiguous, ausência de vínculos e
snapshot inválido não são promovidos a oficiais. Não exige mudar o contrato HTTP.

## Validação manual e rollback

Testes preparados: interpolação em segundos, antes da primeira por opt-in,
preservação oficial, ausência/expiração, isolamento CL/SL/prefixo/feed/pattern,
repetições, distâncias inválidas, limites e consistência da próxima ocorrência.
Teste de serviço usa mocks e verifica uma única leitura do snapshot com GPS e
distâncias preservados. Sem execução pelo Codex:

```bash
cd mobility_backend
php vendor/bin/phpunit --filter 'AnchoredEtaEstimatorTest|OfficialPredictionEtaTest|VehicleProgressServiceTest'
```

Validar manualmente o endpoint já existente com snapshot atual, verificando
eta_status/source/method, integridade dos oficiais e ausência de estimativas além
da última âncora. Se habilitar fase 2, aplicar a configuração pelo fluxo habitual
de deploy/cache Laravel; nenhum comando desse tipo foi executado aqui.

Rollback funcional: enabled=false desliga ambas as estimativas; deixar somente
before_first_enabled=false mantém fase 1. Não há rollback de banco ou Valkey.
Limites são iniciais conservadores, não parâmetros calibrados. Sem histórico ou
trânsito, a estimativa não modela semáforos, embarque, congestionamento ou desvios.
