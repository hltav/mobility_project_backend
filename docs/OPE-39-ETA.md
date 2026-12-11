# OPE-39 — Resolver referências existentes e entregar ETA oficial

> Registro histórico. Os comandos Docker desta etapa são obsoletos. Consulte o [guia atual](../README.md) e a [operação do Processor](../PROCESSOR.md).

## Diagnóstico e implementação genérica

`VehicleProgressService` inicializa ETA com
`confirmed_pattern_stop_cp_link_missing`. Para veículos matched com paradas
futuras, `OperationalStopRepository::confirmedPatternCodes` exige a cadeia:

linha/CL/SL → mapping vigente confirmado → feed publicado → pattern/direção GTFS
→ ocorrência GTFS → referência GTFS confirmed → parada canônica → referência CP
SPTrans confirmed → associação line_stop_sources confirmed do mesmo CL.

Se essa cadeia não produz códigos, o serviço nem lê previsões. O reason inicial
é genérico e também pode permanecer em veículos não elegíveis; não identifica
sozinho qual tabela está vazia. No piloto, o operador informou que as referências
individuais ainda não foram persistidas. Não houve consulta operacional nesta tarefa.

A resolução existente já é genérica, sem números fixos de linha/pattern:
`confirmedPatternCodes`, `ValkeyService::getPredictionSnapshot` e
`OfficialPredictionEta`. `StopReferenceCandidateRepository` e
`StopReferenceCandidateReview` continuam responsáveis pelo diagnóstico de
candidatas; não se criou matching paralelo nem confirmação automática.

O Processor já reutiliza a sessão Olho Vivo para `/Previsao/Linha`, coletor e
cache por CL/SL. Laravel lê o snapshot no máximo uma vez por requisição elegível,
não faz HTTP por parada e associa CP/prefixo exatos. Coleta depende da flag e da
demanda existentes; cache ausente não dispara chamada externa pelo Laravel.

Mudança de contrato aditiva: toda parada futura projetada ganha `eta_minutes`,
`eta_status` e `eta` com motivo explícito. Valores começam indisponíveis e são
enriquecidos pelo caminho existente quando houver referência/previsão válida.
Falha de dependência conserva GPS/progresso/distâncias. ETA do veículo continua
sendo o de next_stop; uma previsão disponível para parada posterior não deve
ser apresentada como ETA da próxima parada sem cobertura.

## Pré-validação manual das identidades

Os sete pares abaixo foram fornecidos pelo operador como evidência histórica do
piloto, não como autorização para confirmar por números iguais. Revalidar banco,
posição física/plataforma, fonte oficial e conflitos antes de executar o writer.
Não se validou novamente a geometria no banco nesta tarefa.

| CP | ID GTFS | pattern_sequence |
|---|---|---:|
| 540014154 | 540014154 | 7 |
| 540014152 | 540014152 | 8 |
| 540014150 | 540014150 | 9 |
| 540014148 | 540014148 | 10 |
| 540014146 | 540014146 | 11 |
| 540014145 | 540014145 | 12 |
| 950014142 | 950014142 | 13 |

Contexto de regressão: linha 736, CL 33859, SL 2, feed 1, rota 360, pattern 618,
direção GTFS 1. Esses valores não aparecem na lógica de produção nem no writer.
Artefatos locais encontrados: `/tmp/ope39-cl33859.json` (paradas oficiais),
`/tmp/ope39-373t-stops.csv`, `/tmp/ope39-373t-query.sql`. O SQL histórico escolhia
o ponto mais próximo; isso é triagem, não confirmação independente. Preservar
snapshot, referência da requisição CL, hash e justificativa da revisão antes que
os temporários desapareçam. Não confundir mtime com horário de captura da fonte.

Reutilizar o diagnóstico somente leitura já existente, com conexão PostgreSQL
configurada pelo operador, sem imprimir segredos:

```bash
PGOPTIONS='-c default_transaction_read_only=on' psql -X -v ON_ERROR_STOP=1 \
  -v line_id=736 -v feed_version_id=1 -v pattern_id=618 -v radius_m=5 \
  -f mobility_backend/database/postgresql/diagnostics/stop_reference_candidates.sql
```

Esse diagnóstico precisa de paradas canônicas SPTrans existentes. Se elas ou as
referências CP confirmed faltarem, usar primeiro o sincronizador oficial de paradas
**já existente**, em operação manual separada: `/admin/sync/stops`, token
administrativo e whitelist restrita ao CL escolhido, corpo
`{"sptrans_line_ids":[33859],"workers":1,"timeout_seconds":60}`. A ação consulta
SPTrans e grava dados; não foi executada aqui. Não substituir essa proveniência
criando CPs a partir de IDs GTFS. Consultar `internal/api/STOPS-BATCH30.md` no
Processor para autenticação/configuração. O writer abaixo recusa CPs ausentes,
pending ou rejeitados em vez de reconstruir esse pipeline.

## Persistência manual, idempotente e reversível

Novo script parametrizado:
`mobility_backend/database/postgresql/diagnostics/confirm_reviewed_stop_links.sql`.
Ele recebe contexto e pares explicitamente revisados, resolve CL/SL e provider
do feed pelo banco e valida publicação/mapping vigente/pattern/ocorrência.
Mantém FK tripla GTFS e constraints existentes. Exige geometria até 5 m como
guarda conservadora deste procedimento de revisão, não como prova automática
ou nova tolerância universal do matcher. Plataformas conflitantes exigem revisão.

Insere somente referências GTFS novas e associações CL/CP novas; nunca altera
canônicas, referências CP ou confirmed/pending/rejected existentes. Mesmo vínculo
confirmed é no-op; conflito ou rejeição aborta toda a transação. Recusa repetição
de parada/CP por ocorrência, pois a previsão não identifica visitas repetidas.
Auditoria da referência: ator, evidência, instante, CL/SL, pattern, sequência e
referência CP. Associações line_stop_sources, sem coluna de auditoria própria,
ficam vinculadas pelo manifesto externo; preservá-lo mesmo em aplicação no-op.

Usa SERIALIZABLE, lock de CP compatível com o writer Go, timeout e constraints;
conflitos concorrentes podem abortar e exigem nova execução/revisão. Não há
upsert que sobrescreva confirmação. Não é scheduler nem API nova de confirmação.

Preparar fora do Git um JSON com os pares realmente revisados no formato
`[{"cp":123,"gtfs_stop_id":"ID_VERIFICADO","pattern_sequence":7}]`.
O exemplo é apenas de formato; não executar com esses valores ilustrativos.
Definir variáveis com IDs reais, ator identificável e referência auditável à
evidência. Para o piloto, usar os sete pares revisados da tabela, após revalidação.

```bash
# Na raiz, conexão PostgreSQL já configurada. Sem apply: ensaio transacional,
# com INSERTs temporários revertidos ao final; não é consulta somente leitura.
psql -X -qAt -v ON_ERROR_STOP=1 \
  -v line_id="$LINE_ID" -v feed_id="$FEED_ID" -v pattern_id="$PATTERN_ID" \
  -v snapshot_cl="$CL" -v actor="$REVIEW_ACTOR" -v evidence="$REVIEW_EVIDENCE" \
  -v review_approved=yes -v reviewed_pairs="$(cat "$REVIEWED_PAIRS_FILE")" \
  -f mobility_backend/database/postgresql/diagnostics/confirm_reviewed_stop_links.sql
```

Esse ensaio pode consumir números de sequência de identidade e obter locks mesmo
com ROLLBACK; executar somente após autorização de escrita de teste. Não o usar
em uma auditoria exclusivamente SELECT. Para persistir deliberadamente, repetir
com `-v apply=true`, guardar stdout em arquivo novo exclusivo (noclobber) e
verificar exit code zero. A saída é o manifesto JSON com somente IDs/linhas
inseridas por aquela execução. Guardar o primeiro manifesto de aplicação;
reexecução idempotente retorna inserted vazio e não substitui o original.

Rollback manual:

```bash
# Ensaio de rollback; apply=true é necessário para efetivar a remoção.
psql -X -v ON_ERROR_STOP=1 -v manifest="$(cat "$MANIFEST_FILE")" \
  -f mobility_backend/database/postgresql/diagnostics/rollback_reviewed_stop_links.sql
```

O rollback compara a linha inteira ao snapshot e apaga somente IDs inseridos
registrados no manifesto, primeiro associações da linha, depois referências GTFS.
Não apaga canônicas, CPs ou registros preexistentes. Recusa linhas alteradas ou
referências que agora atendem outra linha; nesses casos requer revisão separada.
Não reverte feed/mappings nem a sincronização oficial de CPs anterior ao writer.
Manifestos são insumos privilegiados: não editar nem aceitar arquivo não confiável.

## Contrato para o frontend

Exemplo estrutural sem previsão real:

```json
{
  "stop_id": "540014154",
  "stop_sequence": 7,
  "distance_remaining_m": 347.9,
  "eta_minutes": null,
  "eta_status": "unavailable",
  "eta": {
    "status": "unavailable",
    "source": "sptrans",
    "reason": "confirmed_pattern_stop_cp_link_missing",
    "reference_stop_code": null,
    "predicted_arrival_at": null,
    "eta_seconds": null,
    "eta_minutes": null,
    "observed_at": null
  }
}
```

Com previsão comprovada/fresca, eta_status/eta.status tornam-se available e
eta_minutes recebe o valor calculado do horário oficial. Angular consome esses
campos, sem calcular previsão. Preservar candidate_only/not_observed: previsão
de chegada não comprova parada/passagem. Campos do veículo/next_stop continuam
compatíveis; não extrapolar minutos para paradas sem cobertura.

`OfficialPredictionEta` mantém America/Sao_Paulo, hr/t e captura ta datada com
offset, virada de dia com referência única, horizonte até 2h e snapshot com idade
inferior a 20s/valid_until vigente. Minutos são ceil(segundos até chegada/60).
Cache físico de 2min não prolonga frescor. Prefixo, CP, CL/SL divergentes,
duplicatas, ausência de data ou previsão passada não geram minutos.

## Validação pendente e fases

Nenhum teste, SQL, build, chamada externa ou serviço foi executado nesta entrega.
Testes de serviço ampliados verificam status por parada, ausência de vínculo sem
leitura do cache, leitura única, parada sem cobertura e falha de dependência sem
alterar distâncias. Os unitários temporais existentes cobrem frescor, meia-noite,
CL/SL/CP/prefixo e duplicação. Comandos manuais:

```bash
cd mobility_backend
php vendor/bin/phpunit --filter 'OfficialPredictionEtaTest|VehicleProgressServiceTest|ValkeyPredictionSnapshotTest'
# Somente executor PostgreSQL isolado já provisionado:
POSTGRES_STAGE1_TESTS=1 php vendor/bin/phpunit --configuration phpunit.postgresql.xml --filter 'StopReferenceIdentityTest|OperationalStopRepositoryTest'
```

1. Revisar/executar os testes preparados e validar os scripts novos em banco
   descartável; ainda faltam testes de execução integral dos scripts de aplicação
   e rollback, inclusive concorrência. Não alegar que seu SQL passou no PostgreSQL.
2. Revalidar evidência independente e canônicas oficiais; aplicar somente pares
   aprovados em operação manual e validar cache fresco/ETA por veículo/parada.
3. Aplicar o mesmo procedimento parametrizado às demais linhas com revisão de
   conflitos/variantes/circulares. Não foi implementada confirmação automática
   da rede nem homologado novo crosswalk oficial GTFS↔CP.

Os vínculos do piloto continuam sem escrita por esta tarefa. A API só poderá
retornar minutos reais após os vínculos necessários estarem comprovados e
persistidos e houver previsão fresca para o prefixo/CP correspondente.

## Desbloqueio local: preview, mapping e referências são condições separadas

O literal `preview_pattern_operational_link_missing` informado pelo operador
não existe no fluxo Laravel inspecionado; o nome atual é
`preview_pattern_operational_link_unconfirmed`. Conferir a resposta HTTP bruta,
URL/mode e versão do código atendendo a requisição antes de atribuir a diferença
a outra camada. Não foi consultado o runtime para explicar essa divergência.

A rota preview chama `forLine(..., true)` incondicionalmente. Publicar o feed
não muda esse modo nem confirma CL/SL→pattern. Assim, uma requisição preview
continua sem ETA mesmo se já existir mapping confirmado. Para o contrato
operacional, usar `/api/v1/lines/{id}/journey-patterns` e
`/api/v1/lines/{id}/vehicles/stop-progress`; não há redirecionamento implícito.
Se o primeiro não apresentar pattern, revisar os mappings ativos/confirmados.
Para 8000-1, o vínculo linha 1/CL 2506→pattern precisa ser demonstrado e revisado;
não se confirmou que o pattern correto é 1655 só pela hipótese histórica.

Novo diagnóstico parametrizado **SELECT only**, sem Valkey/HTTP e com timeout:

```bash
# Na raiz; conexão PostgreSQL do mesmo banco utilizado pelo Laravel.
psql -X -v ON_ERROR_STOP=1 -v line_id=736 -v feed_id=1 -v pattern_id=618 \
  -f mobility_backend/database/postgresql/diagnostics/eta_link_diagnostics.sql
# Para a hipótese 8000-1: diagnóstico não confirma o pattern informado.
psql -X -v ON_ERROR_STOP=1 -v line_id=1 -v feed_id=1 -v pattern_id=1655 \
  -f mobility_backend/database/postgresql/diagnostics/eta_link_diagnostics.sql
```

O script mostra todos os mappings da linha (inclusive outros feeds, pending ou
expirados), quantidade de patterns operacionais e o primeiro bloqueio da cadeia
por ocorrência. `eligible_for_cached_forecast` significa identidade resolvida,
não previsão disponível. Ambiguidade de CP/ocorrência continua sendo recusada.
Adicionar reviewed_pairs permite conferir também pré-requisitos canônicos antes
da existência da referência GTFS, sem associar por ID numérico automaticamente.

Preparação manual dos sete pares históricos para **revalidação**, não aprovação:

```bash
reviewed_pairs='[
 {"cp":540014154,"gtfs_stop_id":"540014154","pattern_sequence":7},
 {"cp":540014152,"gtfs_stop_id":"540014152","pattern_sequence":8},
 {"cp":540014150,"gtfs_stop_id":"540014150","pattern_sequence":9},
 {"cp":540014148,"gtfs_stop_id":"540014148","pattern_sequence":10},
 {"cp":540014146,"gtfs_stop_id":"540014146","pattern_sequence":11},
 {"cp":540014145,"gtfs_stop_id":"540014145","pattern_sequence":12},
 {"cp":950014142,"gtfs_stop_id":"950014142","pattern_sequence":13}
]'
psql -X -v ON_ERROR_STOP=1 -v line_id=736 -v feed_id=1 -v pattern_id=618 \
  -v reviewed_pairs="$reviewed_pairs" \
  -f mobility_backend/database/postgresql/diagnostics/eta_link_diagnostics.sql
```

Confirmar fonte independente, CL/SL, plataforma, sequência, distância sem
arredondamento e conflitos. Se cp_reference_id estiver vazio, o writer preparado
**não cria CPs canônicos**: é necessário primeiro o pipeline oficial de paradas
já descrito. Se houver referências pending/rejected ou conflitantes, interromper;
o writer não as promove ou substitui. O ensaio padrão do writer usa INSERTs com
ROLLBACK, não é um diagnóstico somente leitura.

Somente depois da revisão e autorização manual, definir REVIEW_ACTOR,
REVIEW_EVIDENCE e um caminho **novo e absoluto** MANIFEST_FILE fora do Git.
Não usar evidência apenas de proximidade/igualdade numérica. A chamada abaixo
persiste deliberadamente; não foi executada pelo Codex:

```bash
(
  set -o noclobber
  psql -X -qAt -v ON_ERROR_STOP=1 -v apply=true \
    -v line_id=736 -v feed_id=1 -v pattern_id=618 -v snapshot_cl=33859 \
    -v actor="$REVIEW_ACTOR" -v evidence="$REVIEW_EVIDENCE" \
    -v review_approved=yes -v reviewed_pairs="$reviewed_pairs" \
    -f mobility_backend/database/postgresql/diagnostics/confirm_reviewed_stop_links.sql \
    > "$MANIFEST_FILE"
)
```

Verificar exit code zero e manter o manifesto original; arquivo produzido por
execução com erro não comprova commit. Se o banco estiver em container, o operador
pode usar a mesma invocação psql via `docker compose exec -T postgres`, com stdin
do script e as variáveis explícitas, em vez de executar outro serviço.
Os valores acima são só parâmetros do piloto; para outra linha usar sua
identidade/pattern e pares revisados. Não existe número específico no resolvedor
Laravel, no diagnóstico ou no writer parametrizado.

Depois, repetir o SELECT de diagnóstico e verificar `eligible_for_cached_forecast`
para cada ocorrência aprovada. Usar rollback pelo manifesto conforme seção anterior.
Não há SQL de confirmação automática de mapping da 8000-1: as previsões reais
por CL/CP/prefixo não comprovam qual Journey Pattern/sentido deve ser confirmado.

### Verificação de previsão e contrato, sem chamar SPTrans pelo Laravel

Na raiz mobility_backend, com ambiente já configurado e PhpRedis disponível, o
comando seguinte lê somente a chave existente e imprime frescor/identidade:

```bash
php artisan tinker --execute='$s=app(\App\Services\ValkeyService::class)->getPredictionSnapshot(33859,2); dump($s ? array_intersect_key($s,array_flip(["schema_version","sptrans_line_id","sptrans_direction","status","fetched_at","valid_until","provider_error_code"])) : null);'
```

Para outro CL, usar o SL cadastrado comprovado. Não reutilizar horários históricos
16:40/16:41/16:42/16:44/16:46 como previsão atual. O worker precisa estar habilitado
e ter demanda recente pelo fluxo GPS existente; polling exclusivo de Stop Progress
não renova essa demanda. Falta de cache exige verificar esse fluxo, não inserir
previsões de exemplo no Valkey. Não é necessário apagar caches nem publicar feed
novamente para cadastrar referências.

Com API_BASE e TOKEN já definidos pelo operador, sem imprimi-los, validar o
endpoint existente (requisição Laravel local; não é consulta direta SPTrans):

```bash
curl -fsS -H "Authorization: Bearer $TOKEN" \
  "$API_BASE/api/v1/lines/736/vehicles/stop-progress" \
  | jq '.data | {mode,status,reason,vehicles:[.vehicles[] | {vehicle_prefix,match_status,eta_minutes,eta,upcoming_stops}]}'
```

Esperar mode operational, match_status matched e ETA available **somente** para
CP/prefixo com previsão fresca e data comprovada. Conferir reference_stop_code,
predicted_arrival_at e observed_at; comparar eta_seconds com chegada menos horário
de avaliação e eta_minutes com ceil(segundos/60). Próxima parada sem cobertura
mantém ETA do veículo nulo, mesmo se outra parada futura tiver previsão.
Se os sete CPs não forem atendidos na observação atual ou o prefixo não estiver
na previsão, unavailable é a resposta correta. Não há mudança Angular necessária
para consumir minutos dos campos atuais após esses pré-requisitos.

Nesta revisão não foi comprovado defeito no resolvedor PHP; sua segurança foi
preservada. O diagnóstico novo e estas instruções foram revisados estaticamente,
sem executar SQL, HTTP, testes, builds ou alterar dados. A aplicação dos scripts
e o comportamento em runtime continuam pendentes de validação manual.
