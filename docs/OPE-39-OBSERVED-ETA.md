# OPE-39 — ETA experimental por deslocamento observado

`ObservedTravelEtaEstimator` é um componente PHP puro, sem I/O e sem integração
com controllers ou VehicleProgressService. **Não produz nada na resposta
operacional nesta etapa.** Não existe worker, polling, tabela, cache ou persistência
novo. Não depende de previsões SPTrans para calcular a estimativa.

## Fonte atual e bloqueio da integração

O handler Go `internal/api/buses.go` transforma as posições da consulta atual em
um array e chama SetJSON em `buses:line:<CL>`, com TTLBuses=60 s. Cada publicação
substitui a anterior. `ValkeyService::getVehicleSnapshot` lê esse único array.
Vários veículos nesse snapshot não são observações consecutivas do mesmo veículo.
Esse caminho não fornece duas posições históricas nem identidade confiável de
viagem/volta. Portanto, não foi implementado adaptador para um histórico inexistente
nesse contrato. Não se afirma inexistência de fontes externas não examinadas.

O PostGIS já calcula along_m e total_m em VehicleProgressRepository; o serviço
público não preserva esses dois valores brutos como histórico. Uma integração
futura deve reutilizar essas medidas do mesmo shape e seleção de projeção,
sem recalcular trajeto por GPS ou distância em linha reta.

## Contrato mínimo interno

Método:

```php
estimate(
    array $observations,
    mixed $remainingDistanceM,
    CarbonImmutable $now,
    array $limits = [],
    ?array $existingEta = null,
): array
```

Recebe exatamente duas observações consecutivas, em ordem anterior/atual.
Cada uma precisa conter:

| Campo | Regra |
|---|---|
| operational_line_id, sptrans_line_id | Inteiros positivos, iguais no par |
| sptrans_direction | Inteiro 1/2, igual no par; sem aritmética com direção GTFS |
| vehicle_prefix | Texto não vazio preservado exatamente, igual no par |
| feed_version_id, pattern_id | Inteiros positivos, iguais no par |
| gtfs_direction_id | Chave presente, null/0/1 e igual no par |
| journey_instance_id | Token não vazio da mesma viagem/janela de continuidade comprovada |
| lap_index | Inteiro não negativo, mesma volta |
| match_status | matched, resolvido pelo caminho operacional confiável |
| projection_ambiguous | false explícito |
| lateral_distance_m | Número finito não negativo dentro do limite |
| observed_at | ISO com data e offset/Z, até seis casas fracionárias |
| along_m | Metros acumulados finitos entre zero e comprimento do shape |
| shape_length_m | Comprimento positivo, igual nas duas observações |

Os tokens de viagem/volta devem ser estabelecidos pelo produtor confiável do
histórico, com limites explícitos de continuidade. Não gerar token apenas de
CL/prefixo/feed/pattern, da seleção Angular ou do startup do processo. Se não
for possível distinguir viagem/volta, devolver indisponibilidade. Dois pontos
por si sós não provam que não houve troca de viagem; o estimador valida o
contrato recebido, não cria essa prova. Há recusa adicional de progresso regressivo.

remainingDistanceM deve vir da mesma observação/projeção atual e de uma parada
futura daquele mesmo feed/pattern. Aceita somente int/float finito e positivo,
limitado ao trecho restante do shape. O adaptador futuro deve verificar esse
contexto; o escalar sozinho não carrega identidade da parada. Não usar a lista
visual filtrada/ocultada da timeline como fonte do histórico.

## Fórmula, tempo e limites

Velocidade = (along_atual - along_anterior) / (tempo_atual - tempo_anterior).
Tempo de viagem desde a observação = distância_restante / velocidade.
ETA no instante da avaliação = tempo_de_viagem - idade_da_observação_atual.
Arredonda segundos para cima e minutos com ceil(segundos/60).

Não inventa velocidade fixa. Zero progresso é stationary; progresso pequeno,
negativo, salto ou velocidade fora da faixa não gera ETA. Se o tempo estimado
já decorreu, retorna unavailable, sem afirmar chegada/passagem e sem fabricar zero.
O resultado indica velocidade média de uma janela passada, não velocidade futura
comprovada, permanência ou passagem por parada.

Defaults, configuráveis somente por argumento do componente isolado:

- observações com idade inferior a 90 s; velocidade expira após 15 s da observação atual;
- intervalo entre observações de 5–60 s;
- deslocamento de 10–1.000 m;
- velocidade de 0,5–25 m/s;
- distância lateral máxima de 100 m;
- horizonte máximo de 1.800 s desde a observação atual.

Timestamps devem crescer, não podem estar no futuro e datas inválidas são recusadas.
Parâmetros não podem ultrapassar tetos de segurança: idade de velocidade 60 s,
observações 300 s, intervalo 120 s, horizonte 3.600 s, velocidade 40 m/s, salto
3.000 m e distância lateral 100 m. Validade da velocidade deve ser ao menos 1 s.
Viagem/volta/feed/pattern/sentido ou comprimento de shape divergentes abortam o
cálculo. Não há wrap automático em circular. Parâmetros inválidos devolvem
invalid_estimator_configuration. São limites iniciais conservadores, não calibrados.

Resultado interno válido: status=estimated, source=observed_gps_along_shape,
method=observed_along_shape_displacement, experimental=true, eta_seconds,
eta_minutes, predicted_arrival_at em America/Sao_Paulo, observed_at,
estimated_at, valid_until e speed_mps. Não é previsão oficial; CP fica null.
Indisponibilidade inclui reason explícito e campos de previsão nulos.
valid_until está vinculado ao timestamp GPS, não ao momento da chamada; o
componente revalida a idade a cada avaliação. Não deve ser reaproveitado após expirar.

Se existingEta tiver status available ou estimated de outra fonte (oficial ou
âncoras), devolve o objeto intacto. Uma estimativa anterior da própria fonte GPS
nunca evita nova validação das observações nem prolonga sua validade.
A camada chamadora continua responsável pelo frescor dessa previsão de maior
prioridade; este componente não a revalida nem a substitui.

## Testes e integração futura

Fixtures inteiramente sintéticas cobrem velocidade/ETA, idade da observação,
parado, observação única, datas inválidas/iguais/futuras, expiração, saltos/ruído,
velocidade impossível, feed/pattern/sentido/veículo/viagem/volta divergentes,
regressão, projeção ambígua, distância inválida, horizonte e preservação de ETA.
**Não executados.** Comando manual, sem serviços externos:

```bash
cd mobility_backend
php vendor/bin/phpunit --filter ObservedTravelEtaEstimatorTest
```

Prioridade planejada, somente após validar uma fonte histórica confiável:

1. ETA oficial SPTrans fresco.
2. ETA derivado das âncoras oficiais.
3. ETA experimental por deslocamento observado elegível.
4. ETA unavailable quando faltar evidência.

Pendências: fonte de observações consecutivas com continuidade comprovada;
adaptador PostGIS que preserve along_m/total_m e contexto; confirmação do vínculo
da distância à mesma observação; controle de expiração e prioridade; validação
manual em trajetos reais e flag explícita de integração futura. Nenhum contrato
público foi alterado nem existe ativação operacional deste estimador nesta entrega.
Dois pontos não modelam trânsito, aceleração, semáforos, paradas ou permanência;
saltos menores dentro dos limites e erros GPS plausíveis continuam uma limitação.
