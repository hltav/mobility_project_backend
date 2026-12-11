# OPE-39 — Materializar a cadeia de referências para ETA

> Registro histórico. Os comandos Docker desta etapa são obsoletos. Consulte o [guia atual](../README.md) e a [operação do Processor](../PROCESSOR.md).

Procedimento manual, não executado pelo Codex. Escopo inicial: linha 736,
CL 33859/SL 2, feed 1/pattern 618. Os números são parâmetros deste piloto;
writer, resolvedor e SQL de confirmação continuam genéricos.

## Reutilização e correção pontual

`POST /admin/sync/stops` → `GetStopsByLineContext` →
`stops.Repository.UpsertStopsForLine` → `upsertStop` / `linkStop`.

Essa ação do Processor principal consulta somente CLs enviados e autorizados.
Transação por CL: grava `bus_stops`, `stop_source_references` SPTrans/CP,
`bus_stop_line` e `line_stop_sources` oficiais CL/CP. Não grava referência GTFS,
não transforma proximidade em identidade e não usa sequência da resposta como
ordem do percurso. Não usar `cmd/syncsptransstops`: esse CLI faz busca ampla.

As canônicas SPTrans são independentes das paradas GTFS importadas. Depois da
coleta oficial, o SQL `confirm_reviewed_stop_links.sql` liga cada parada GTFS
explicitamente revisada ao canônico do CP existente. Não há necessidade de nova
importação GTFS nem de duplicar o sincronizador.

Foi corrigida uma lacuna no writer: `linkStop` anteriormente promovia qualquer
associação existente para confirmed. Agora pending/rejected causam erro e rollback
da transação do CL, inclusive de atualizações canônicas feitas antes do conflito.
Referências CP pending/rejected já eram recusadas pelo writer. Confirmações
existentes mantêm identidade e estado; coleta normal ainda atualiza os atributos
oficiais das canônicas e raw_attributes/timestamps de referências confirmadas.
Idempotência significa ausência de duplicações, não imutabilidade de timestamps.

Teste de integração existente ampliado com fixtures sintéticas para pending e
rejected, preservação de nome/status e rollback do lote. Não foi executado.
A imagem do Processor usada na operação deve conter essa correção, depois de
validada manualmente; este trabalho não recompilou nem recriou o container.

## 1. Preparar configuração explícita e registrar o estado inicial

Usar o Compose/overrides efetivamente já utilizados no ambiente. Exemplo de base
local, sem executar build/restart automaticamente:

```bash
cd ~/Projects/OPEN_TRANSIT/mobility_project
compose=(docker compose -f docker-compose.yml -f docker-compose.infra.yml -f docker-compose.gtfs-local.yml)
# Acrescentar todos os overrides já em uso, inclusive previsões quando aplicável.
# compose+=(-f docker-compose.predictions-local.yml)
# compose+=(-f docker-compose.catalog-local.yml)
compose+=(-f docker-compose.stops-batch-local.yml)

export PROCESSOR_STOPS_ALLOWED_CLS=33859
read -rs -p 'Token administrativo existente (mínimo 32 caracteres): ' PROCESSOR_ADMIN_TOKEN
printf '\n'
export PROCESSOR_ADMIN_TOKEN
ope39_run_dir=$(mktemp -d /tmp/ope39-materialize.XXXXXX)
```

Exportar no host não altera um container já iniciado. Se a whitelist/token ainda
não estiverem configurados no Processor, aplicar a configuração em manutenção
separada, preservando todos os overrides. Não iniciar uma segunda instância.
A verificação abaixo não imprime o token nem consulta SPTrans:

```bash
"${compose[@]}" exec -T processor sh -c '
 test "$PROCESSOR_STOPS_ALLOWED_CLS" = "33859" &&
 test "${#PROCESSOR_ADMIN_TOKEN}" -ge 32
'
```

Se falhar, interromper e corrigir a configuração antes da coleta. A igualdade
acima restringe este piloto; o parser de produção aceita listas explícitas de até
60 CLs. O handler valida CL/SL contra public.lines antes de chamar o fornecedor.

Antes de coletar, obter o diagnóstico e guardar resultados na pasta exclusiva:

```bash
"${compose[@]}" exec -T postgres \
 psql -X -U open_transit -d open_transit -P pager=off -v ON_ERROR_STOP=1 \
 -v line_id=736 -v feed_id=1 -v pattern_id=618 \
 < mobility_backend/database/postgresql/diagnostics/eta_link_diagnostics.sql \
 > "$ope39_run_dir/before.txt"
```

Para conferir CPs canônicos mesmo sem referências GTFS, repetir com reviewed_pairs
da seção de ativação de [OPE-39-ETA](OPE-39-ETA.md). Esses sete pares históricos
exigem revalidação da fonte, plataforma, sequência e geometria antes da confirmação.
Os 61 gtfs_reference_missing não significam que faltam 61 paradas canônicas:
somente as paradas com CP comprovado poderão ganhar previsão oficial.

Se for exigida reversão integral da coleta SPTrans, registrar ANTES dela as
pré-imagens de bus_stops, referências CP, vínculos legados e line_stop_sources
afetados, com recuperação revisada. O endpoint não fornece manifesto dessas
alterações. Não confundir o rollback GTFS abaixo com restauração integral dessa
coleta; não executar a coleta antes desse preparo se esse for o requisito.

## 2. Coletar somente o CL piloto no Processor principal

A chamada seguinte é operação manual deliberada: consulta SPTrans e grava dados.
Codex não a executou. O handler usa token, whitelist, um worker, timeout,
cancelamento e exclusão mútua no processo; não coleta outras linhas por busca.

```bash
"${compose[@]}" exec -T processor sh -c '
 wget -T 90 -qO- \
  --header="Authorization: Bearer $PROCESSOR_ADMIN_TOKEN" \
  --header="Content-Type: application/json" \
  --post-data='"'"'{"sptrans_line_ids":[33859],"workers":1,"timeout_seconds":60}'"'"' \
  "http://127.0.0.1:${PORT:-8080}/admin/sync/stops"
' > "$ope39_run_dir/collection.json"
python3 -m json.tool "$ope39_run_dir/collection.json"
```

Aceitar somente resposta completed, um CL processado, nenhum não processado,
errors=0 e resultado desse CL collected/SL 2. Empty não materializa referências.
Não presumir que o fornecedor continua devolvendo exatamente sete paradas;
conferir as identidades persistidas antes de confirmar apenas os pares revisados.
Se houver persistence_error, não insistir para sobrescrever pending/rejected:
resolver o conflito em revisão separada. Reexecução legítima não duplica CPs.

## 3. Confirmar somente os pares revisados

Repetir `eta_link_diagnostics.sql` com reviewed_pairs e verificar os pré-requisitos
canônicos. Para os sete pares do piloto, sequências 7–13, revisar:

- CP oficial confirmado e identidade CL 33859/SL 2;
- feed/pattern e sequência corretos, geometria/plataforma compatíveis;
- evidência independente e rastreável, sem confirmação por número/proximidade;
- ausência de referência GTFS conflitante ou ambiguidade de ocorrência.

Usar os parâmetros e o JSON de sete pares já documentados em
[OPE-39-ETA](OPE-39-ETA.md), com REVIEW_ACTOR e REVIEW_EVIDENCE reais:

```bash
# reviewed_pairs deve conter somente os pares cuja revisão acabou de ser concluída.
"${compose[@]}" exec -T postgres \
 psql -X -qAt -U open_transit -d open_transit -v ON_ERROR_STOP=1 \
 -v line_id=736 -v feed_id=1 -v pattern_id=618 -v snapshot_cl=33859 \
 -v actor="$REVIEW_ACTOR" -v evidence="$REVIEW_EVIDENCE" \
 -v review_approved=yes -v reviewed_pairs="$reviewed_pairs" -v apply=true \
 < mobility_backend/database/postgresql/diagnostics/confirm_reviewed_stop_links.sql \
 > "$ope39_run_dir/links-manifest.json"
```

Executar somente uma vez para esse arquivo de manifesto e conferir exit code zero.
Em reexecução, usar outro nome/diretório e preservar o primeiro manifesto. O SQL
é insert-only/no-op para referências existentes compatíveis e aborta em conflitos.
Não confirmar as outras 54 ocorrências sem comprovação. O writer não publica
feed, não confirma mapping nem faz chamada externa. Sem apply=true, realiza
ensaio com INSERTs e ROLLBACK: não é consulta somente leitura.

## 4. Menor comprovação necessária

Repetir o mesmo diagnóstico somente leitura, salvando em after.txt:

```bash
"${compose[@]}" exec -T postgres \
 psql -X -U open_transit -d open_transit -P pager=off -v ON_ERROR_STOP=1 \
 -v line_id=736 -v feed_id=1 -v pattern_id=618 \
 < mobility_backend/database/postgresql/diagnostics/eta_link_diagnostics.sql \
 > "$ope39_run_dir/after.txt"
cat "$ope39_run_dir/after.txt"
```

Critério mínimo: pelo menos uma ocorrência aprovada com eligible_codes=1,
eligible_occurrences=1 e diagnosis=eligible_for_cached_forecast. Se os sete pares
continuarem válidos/únicos e forem aplicados, esperar esse resultado nas sequências
7–13. As demais podem continuar gtfs_reference_missing. Isso comprova elegibilidade
da identidade, não existência de previsão fresca. ETA numérico ainda depende de
snapshot CL/SL fresco, CP/prefixo exatos e contexto temporal válido.

## 5. Rollback funcional e limite da reversibilidade

Para retirar somente os vínculos GTFS/CL novos registrados na etapa 3:

```bash
"${compose[@]}" exec -T postgres \
 psql -X -U open_transit -d open_transit -v ON_ERROR_STOP=1 \
 -v manifest="$(cat "$ope39_run_dir/links-manifest.json")" -v apply=true \
 < mobility_backend/database/postgresql/diagnostics/rollback_reviewed_stop_links.sql
```

O script compara snapshots, remove somente inserções do manifesto e recusa
alterações posteriores/dependências de outras linhas. Não remove referências
confirmadas preexistentes, CPs, canônicas, feed ou mappings. Associações CL/CP
criadas pela coleta da etapa 2 não integram esse manifesto e permanecem oficiais.
Restaurar também a whitelist anterior na configuração, em manutenção separada.

**Limite explícito:** a materialização SPTrans existente não tem undo automático:
ela pode atualizar atributos de canônicas/referências CP existentes. O rollback
acima desfaz a habilitação GTFS do ETA, não todos os efeitos da coleta. Reversão
integral de dados exige pré-imagens, comparação com o estado pós-coleta e revisão
de dependências/concorrência antes de restaurar. Não apagar por lista de CP ou por
intervalo de IDs. Essa automação de undo não foi implementada neste timebox.

## Validação preparada, sem execução

O teste `TestPublicRepositoriesAndHTTPContracts` cobre reexecução sem duplicação,
rollback de lote e agora preservação de pending/rejected. Executar somente no
executor PostgreSQL isolado já provisionado, com PROCESSOR_POSTGRES_TESTS=1;
o próprio teste recusa banco diferente de open_transit_test/host postgres:

```bash
cd mobility_processor
PROCESSOR_POSTGRES_TESTS=1 go test ./internal/integration \
 -run '^TestPublicRepositoriesAndHTTPContracts$' -count=1 -v
```

Não apontar esse teste para open_transit operacional. Nenhuma execução de teste,
SQL, HTTP, build, serviço ou coleta foi realizada pelo Codex nesta etapa.
As alterações locais preexistentes foram preservadas.
