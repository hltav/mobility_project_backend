# OPE-39 — Diagnóstico oficial e expansão operacional GTFS

## ETA oficial: causa demonstrável e limites da análise

`prediction_snapshot_or_identity_unavailable` nasce na primeira validação de
OfficialPredictionEta, antes de tempo, CP/prefixo e interpolação. Indica snapshot
ausente/ilegível, schema/source divergente, CL/SL incompatível, status diferente
de available ou provider_error_code presente. Expiração usa outro motivo:
prediction_expired_or_invalid_time. Erro de horário/CP não explica aquele motivo
inicial. No fluxo normal do Stop Progress, chegar a esse validador significa que
um CP já foi resolvido para a ocorrência; não é o bloqueio GTFS↔CP anterior.

Não houve acesso Valkey/PostgreSQL/HTTP nesta investigação. Portanto não se afirma
qual desses estados ocorre agora nas linhas piloto. Previsões históricas
disponíveis não comprovam disponibilidade do snapshot atual.

Foi mantido o reason público existente e acrescentado diagnostic_reason seguro:
snapshot_missing_or_unreadable, snapshot_schema_mismatch, snapshot_source_mismatch,
snapshot_cl_mismatch, snapshot_direction_mismatch, provider_returned_no_predictions,
provider_collection_failed, snapshot_status_invalid ou snapshot_contains_provider_error.
Não há conversão permissiva de IDs nem aumento de TTL/frescor. ValkeyService
continua colapsando cache ausente, JSON inválido e falha Redis em null; esse caso
exige verificar conexão/chave/configuração, sem expor mensagens de exceção.

Contratos compatíveis no código: Go publica schema_version numérico 1, source
sptrans, CL/SL numéricos, CP numérico e prefixo textual na chave
`sptrans:prediction:v1:cl:<CL>:sl:<SL>`. Laravel lê o objeto diretamente, sem
envelope extra, e exige esses tipos/identidades exatamente. Go publica status
available/empty/provider_error; erro do fornecedor pode substituir o resultado
anterior por um snapshot provider_error. Não se reutiliza previsão antiga como
se continuasse válida. Frescor semântico 20 s e retenção física 2 min permanecem.

Não foi demonstrada regressão que elimine ETA oficial válido pela interpolação:
o serviço calcula os oficiais primeiro; AnchoredEtaEstimator preenche somente
unavailable/null, revalida âncoras e devolve o original em inconsistência/erro.
Uma âncora incoerente bloqueia estimativas, preservando os oficiais. A revisão
não justifica remover essas guardas. Não foi ativado ObservedTravelEtaEstimator;
ele e o componente de histórico continuam isolados, sem fonte de continuidade.

Prioridade: oficial fresco → âncoras oficiais → GPS somente após integração e
continuidade confiáveis → unavailable. Estimates usam estimated, nunca available.

## Diagnóstico manual do cache — leitura somente

Executar em mobility_backend com o ambiente já configurado. O comando não chama
SPTrans, não grava cache e imprime somente identidade/status/frescor e classificação:

```bash
php artisan tinker --execute='$service=app(\App\Services\ValkeyService::class); $eta=new \App\Services\OfficialPredictionEta; foreach ([[2506,1],[33859,2]] as [$cl,$sl]) { $s=$service->getPredictionSnapshot($cl,$sl); dump(["cl"=>$cl,"sl"=>$sl,"snapshot_issue"=>$eta->snapshotIssue($s,$cl,$sl),"metadata"=>$s ? array_intersect_key($s,array_flip(["schema_version","source","sptrans_line_id","sptrans_direction","status","fetched_at","valid_until","provider_error_code"])) : null]); }'
```

Com API local e credenciais do operador já configuradas, conferir resposta bruta
operacional, source, reason e diagnostic_reason. Não usar preview para validar
ETA operacional; publicação do feed não converte rota preview em operacional.

```bash
curl -fsS -H "Authorization: Bearer $TOKEN" \
 "$API_BASE/api/v1/lines/736/vehicles/stop-progress" \
 | jq '.data | {mode,status,reason,vehicles:[.vehicles[] | {vehicle_prefix,eta,eta_minutes}]}'
```

Para missing_or_unreadable: verificar instância/DB/prefixo da conexão e existência
da chave pelo operador; não supor erro de provider. Para provider_collection_failed:
verificar o código seguro e os logs do coletor, autenticação/backoff, sem despejar
tokens/cookies. Para empty: não fabricar minutos. Para identidade divergente:
corrigir a origem da chave/configuração, sem cast que masque CL/SL errado.
Para snapshot ausente/velho, verificar flag SPTRANS_PREDICTIONS_ENABLED e demanda:
somente consultas ao fluxo Go `/buses/{CL}` registram demanda; polling servido
inteiramente pelo Laravel/Stop Progress não a renova. Nada disso foi executado aqui.

## Cobertura GTFS: publicação não é por linha

O último estado informado foi 2.398 registros SPTrans/1.199 códigos distintos.
Não é uma contagem atual verificada nesta execução. A estrutura admite vários
CLs/sentidos por código, e GTFS contém variantes/patterns distintos por feed.

`ingest.feed_publications` tem uma versão ativa por fonte. A função promote_feed
publica um feed ready, com expected_generation, ator, motivo e evento de auditoria.
Views gtfs.active_* expõem todas as rotas/patterns desse feed. Feed 1 publicado
já disponibiliza seus dados GTFS; não precisa importar/publicar novamente para
cada linha operacional. Disponibilizar uma linha exige mapping confirmed vigente
com feed/rota/pattern/direção compatíveis. Progresso também exige geometria válida,
paradas e resolução de variante; ETA exige referências GTFS/canônica/CP/CL.

Novo script SELECT-only `gtfs_operational_coverage.sql` mede: registros/códigos,
discovery por código completo, rota confirmada publicada, pattern confirmado,
geometria/paradas, pattern operacional único, ambiguidades de variante e pelo
menos uma ocorrência CP elegível. Última métrica não garante previsão no Valkey.
O relatório detalhado seleciona até 30 códigos e inclui todos os CLs cadastrados
nesses códigos; código exato não prova orientação. Não usa proximidade ou SL−1.

## Diagnóstico SQL e seleção de lote — somente leitura

Na raiz, usando conexão de diagnóstico com SELECT, sem ampliar grants da API:

```bash
psql -X -v ON_ERROR_STOP=1 -v max_codes=10 \
 -f mobility_backend/database/postgresql/diagnostics/gtfs_operational_coverage.sql
```

Se psql estiver somente no container PostgreSQL já existente, usar o Compose do
ambiente com `exec -T postgres psql ...` e fornecer o arquivo por stdin. Não
iniciar/recriar serviços nem repetir backups para obter essas contagens.

Para cada contexto escolhido, o diagnóstico existente mostra os bloqueios por
ocorrência. Os IDs abaixo são apenas referências manuais, não regras de produção:

```bash
psql -X -v ON_ERROR_STOP=1 -v line_id=1 -v feed_id=1 -v pattern_id=1655 \
 -f mobility_backend/database/postgresql/diagnostics/eta_link_diagnostics.sql
psql -X -v ON_ERROR_STOP=1 -v line_id=736 -v feed_id=1 -v pattern_id=618 \
 -f mobility_backend/database/postgresql/diagnostics/eta_link_diagnostics.sql
```

## Expansão por lote — preparação e execução manual separadas

1. Executar cobertura, escolher pequeno lote de códigos completos e manter ambos
   os CLs/sentidos. Revisar identidades e limitar a lista administrativa a 60 CLs;
   se um conjunto exceder esse limite, dividi-lo sem descartar variantes.
2. Rodar o matcher existente em dry-run por ID interno, sempre com feed explícito.
   Ele carrega também os pares do mesmo código e detecta conflitos entre sentidos.
   Não usar dry-run irrestrito ou --confirm-write neste diagnóstico.
3. Revisar evidência orientada e conflitos. Confirmar mapping somente por decisão
   explícita comprovada; supported e código exato não significam confirmed.
   Não foi implementado um novo confirmador automático de mappings neste trabalho.
4. Materializar CPs oficiais pelo endpoint administrativo existente apenas quando
   necessário, com whitelist exata, workers=1 e timeout limitado. Essa etapa faz
   HTTP/gravações, exige autorização operacional e não pertence ao diagnóstico.
5. Revisar pares GTFS↔CP por contexto/feed/plataforma e aplicar o writer existente
   confirm_reviewed_stop_links.sql, um contexto por transação e manifesto. O writer
   é insert-only/no-op para confirmed compatível e aborta em conflitos/pending/rejected.
   Preservar referências CP e decisões existentes; não copiar associação entre feeds.
6. Reexecutar cobertura/diagnóstico e validar ETA com snapshot atual. Só expandir
   o lote seguinte depois da revisão. Rollback GTFS usa o manifesto, recusando
   alterações/dependências posteriores; não apaga canônicas, CPs, feed ou mappings.

Exemplo de comando **diagnóstico**, assumindo o CLI já disponível no Processor
principal (nenhum build/deploy foi executado):

```bash
timeout 15s docker exec mobility_processor timeout 12 /tmp/ope38-matchroutes \
 --feed-version "$FEED_ID" --dry-run --line-id "$LINE_ID"
```

Executar sequencialmente para a lista revisada, com orçamento total explícito;
não confundir um relatório por linha com ausência de comparação entre os sentidos.
Se o binário não estiver disponível, preparar sua instalação em tarefa separada.
Os comandos de aplicação auditada e rollback já estão em
[OPE-39-ETA](OPE-39-ETA.md) e a materialização oficial em
[OPE-39-MATERIALIZE-STOPS](OPE-39-MATERIALIZE-STOPS.md). Não foi criado script
que execute automaticamente publicação, backfill ou confirmação em lote.

## Validação e pendências

Testes preparados para a classificação adicional preservando o reason anterior,
sem relaxar tipos, e regressões existentes de prioridade oficial/interpolação:

```bash
cd mobility_backend
php vendor/bin/phpunit --filter 'OfficialPredictionEtaTest|AnchoredEtaEstimatorTest|VehicleProgressServiceTest|ValkeyPredictionSnapshotTest'
```

Não executados. Também não foi executado SQL, HTTP, Docker, build, backup ou
operação de dados. Pendem o snapshot atual para identificar a causa concreta,
execução do relatório SQL no banco real, revisão de orientação/variantes/CPs e
ensaio isolado dos scripts de confirmação/rollback antes da aplicação operacional.
Nenhum ETA numérico ou contagem atual foi fabricado nesta entrega.
