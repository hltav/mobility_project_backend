# Executores PostgreSQL isolados — P0.4O.2

Use `docker/compose.test.yml` com `--env-file` exclusivo de testes. O projeto `open-transit-tests` usa rede interna e volume próprios, com PostgreSQL acessível apenas aos serviços desse projeto. Os targets em `dockerfiles/` usam a raiz como contexto de build. Os executores montam somente paths selecionados em modo leitura e recebem senhas por arquivos de secrets dedicados.

## Provisionamento posterior obrigatório

Em autorização futura, criar ambos os bancos no cluster exclusivo de testes e provisionar:

- Logins com prefixo reservado `ot_test_`, com senhas em arquivos próprios legíveis pelo UID
  executor. O provisionador tem credencial distinta dos executores comuns.
- Em **cada banco**, schema `test_control` e tabela `test_control.cluster_identity` com
  `singleton boolean PRIMARY KEY CHECK(singleton)`, `cluster_id text NOT NULL` e
  `purpose text NOT NULL`. Inserir exatamente uma linha, singleton=true, purpose
  `open-transit-tests`, e cluster_id igual a um identificador aleatório exclusivo do
  cluster, fornecido aos executores como `TEST_PG_CLUSTER_ID`.
- Criar o marcador usando o bootstrap isolado **antes** do schema-tools. Não há bypass no
  executor para um marcador ausente. A instalação canônica não cria esse marcador.
- Propriedade do marcador no administrador isolado; revogar CREATE/escrita dos executores
  no schema/tabela e conceder somente USAGE/SELECT necessários. Não conceder memberships
  capazes de assumir o proprietário ou roles administrativas aos executores comuns.
- Instalar explicitamente as migrations nos dois bancos e provisionar os grupos existentes.
  O marcador deve persistir durante testes/rollbacks da trilha canônica.
- Conceder aos logins de testes apenas as operações necessárias às suítes, incluindo as
  trocas de grupo e a instrumentação DDL controlada do Go. Não confundir esses logins
  com a role mínima da aplicação em produção. DDL de fixtures não autoriza alterar o marcador.

O preflight verifica, em transação read-only, database, session_user/current_user, atributos
administrativos e memberships, marcador único e ausência de open_transit no cluster.
Nos executores comuns também exige ausência de escrita no marcador. O provisionador é
exceção explícita à restrição administrativa e só aceita a instalação canônica exata.
Nenhum erro imprime credenciais, nomes dos logins ou mensagens brutas do driver.

## Comandos manuais futuros, não executados

Somente após configuração exclusiva, provisionamento do marcador, logins/grants e bancos:

```sh
# Diagnóstico: não abre conexão, não executa testes.
docker compose --env-file /caminho/config-exclusiva-testes -f docker/compose.test.yml run --rm --no-deps laravel-tests php --version
docker compose --env-file /caminho/config-exclusiva-testes -f docker/compose.test.yml run --rm --no-deps processor-tests go version

# Instalação explícita, com marcador já existente; repetir para o outro banco permitido.
docker compose --env-file /caminho/config-exclusiva-testes -f docker/compose.test.yml run --rm --no-deps -e TEST_PG_EXECUTE=1 -e TEST_PG_PROVISION=1 schema-tools php artisan schema:install-postgresql --force

docker compose --env-file /caminho/config-exclusiva-testes -f docker/compose.test.yml run --rm --no-deps -e TEST_PG_EXECUTE=1 laravel-tests php vendor/bin/phpunit --configuration phpunit.postgresql.xml
docker compose --env-file /caminho/config-exclusiva-testes -f docker/compose.test.yml run --rm --no-deps -e TEST_PG_EXECUTE=1 processor-tests go test ./...
```

O Go preflight usa `go run ./cmd/checktestcluster` com dependências já presentes no target
processor-tools e GOFLAGS=-mod=readonly. Não altera o módulo nem carrega dotenv.

O executor histórico `processor-tools` corresponde a `processor-tests`, que mantém o target `processor-tools` e executa `go test` mediante opt-in. O antigo executor `postgres-tools` tem suas responsabilidades no `laravel-tests` (PHPUnit) e no `schema-tools` (provisionamento manual), ambos com o target `postgres-tools`. Esses comandos passam pelo preflight de identidade do cluster. Os diagnósticos de versão continuam disponíveis. Use caminhos absolutos para os arquivos de segredos.

As integrações do Laravel Go exigem fixtures próprias via socket Unix (`SANCTUM_FIXTURE_SOCKET` e `OPE68_FIXTURE_SOCKET`) ou PostgreSQL descartável para `laraveltest.RefreshDatabase`. O projeto Compose de testes atual cobre os executores históricos do Processor e do PHP. Veja os pré-requisitos da suíte Go no [guia do módulo](../mobility_backend_go/README.md).

## Limites

Validação desta entrega é estática e por cenários inválidos sem conexão. A consulta de
identidade, autenticação, grants e suites ainda exigem validação operacional autorizada.
O marcador é um identificador, não um segredo nem prova criptográfica: um administrador
pode copiá-lo. O isolamento de rede/volume e a custódia das credenciais continuam essenciais.
Os comandos executados depois do preflight são código confiável do repositório; isto não é
uma sandbox para código hostil ou overrides arbitrários de Docker. `go test` pode criar
fixtures e instrumentação; não executar suites concorrentes no mesmo banco.

## OPE-45 · Homologação manual

Rodar os blocos em ordem, na mesma sessão Bash. O primeiro prepara um projeto de teste dedicado, `open-transit-tests-ope45`, a partir do Compose isolado. A sessão precisa de Docker Compose, OpenSSL, Composer e PHP compatível com o lock do backend, caso `vendor` ainda esteja ausente. Usar o perfil isolado também para os testes Laravel sem banco, que usam fakes. Nenhum bloco abaixo se destina ao banco ativo.

### 1. Configuração exclusiva e verificação do isolamento

```bash
set -euo pipefail
# Execute a partir da raiz do checkout atual.
umask 077
export OPE45_TEST_ENV="$HOME/.config/open-transit/ope45-test.env"
ope45_secrets="$(dirname "$OPE45_TEST_ENV")/ope45-secrets"
install -d -m 700 "$(dirname "$OPE45_TEST_ENV")" "$ope45_secrets"

if [[ ! -e "$OPE45_TEST_ENV" ]]; then
  for role in owner laravel processor; do
    [[ -s "$ope45_secrets/$role" ]] || (set -C; openssl rand -hex 32 > "$ope45_secrets/$role")
  done
  (
    set -C
    cat > "$OPE45_TEST_ENV" <<ENV
TEST_PG_ADMIN_USER=ot_test_ope45_owner
TEST_PG_LARAVEL_USER=ot_test_ope45_laravel
TEST_PG_PROCESSOR_USER=ot_test_ope45_processor
TEST_PG_ADMIN_PASSWORD_FILE='$ope45_secrets/owner'
TEST_PG_LARAVEL_PASSWORD_FILE='$ope45_secrets/laravel'
TEST_PG_PROCESSOR_PASSWORD_FILE='$ope45_secrets/processor'
TEST_PG_CLUSTER_ID=$(openssl rand -hex 16)
TEST_LOCAL_UID=$(id -u)
TEST_LOCAL_GID=$(id -g)
ENV
  )
fi
chmod 600 "$OPE45_TEST_ENV"
# Carregar apenas o arquivo exclusivo gerado acima ou seu equivalente já conferido.
source "$OPE45_TEST_ENV"
export OPE45_TEST_CLUSTER_ID="$TEST_PG_CLUSTER_ID"
export OPE45_TEST_DB_OWNER="$TEST_PG_ADMIN_USER"
[[ "$OPE45_TEST_DB_OWNER" == ot_test_ope45_owner ]]
[[ "$TEST_PG_LARAVEL_USER" == ot_test_ope45_laravel && "$TEST_PG_PROCESSOR_USER" == ot_test_ope45_processor ]]
[[ "$OPE45_TEST_CLUSTER_ID" =~ ^[0-9a-f]{32}$ ]]
for secret in "$TEST_PG_ADMIN_PASSWORD_FILE" "$TEST_PG_LARAVEL_PASSWORD_FILE" "$TEST_PG_PROCESSOR_PASSWORD_FILE"; do
  [[ -r "$secret" && "$(cat "$secret")" =~ ^[0-9a-f]{64}$ ]]
done

ope45_compose() {
  docker compose -p open-transit-tests-ope45 --env-file "$OPE45_TEST_ENV" -f docker/compose.test.yml "$@"
}
ope45_psql() {
  local db="$1"
  shift
  ope45_compose exec -T postgres sh -ec '
    export PGPASSWORD="$(cat /run/secrets/test_admin_password)"
    exec psql -X -v ON_ERROR_STOP=1 -h /var/run/postgresql -U "$POSTGRES_USER" "$@"
  ' psql -d "$db" "$@"
}
ope45_compose config --quiet
ope45_compose up -d --wait postgres
ope45_cid="$(ope45_compose ps -q postgres)"
[[ "$(docker inspect -f '{{index .Config.Labels "com.docker.compose.project"}}' "$ope45_cid")" == open-transit-tests-ope45 ]]
[[ "$(docker inspect -f '{{index .Config.Labels "org.open-transit.environment"}}' "$ope45_cid")" == test ]]
[[ "$(docker inspect -f '{{len .NetworkSettings.Networks}}' "$ope45_cid")" == 1 ]]
[[ "$(docker network inspect -f '{{.Internal}}' open-transit-tests-ope45_test_postgresql)" == true ]]
[[ "$(docker inspect -f '{{range .Mounts}}{{if eq .Destination "/var/lib/postgresql"}}{{.Name}}{{end}}{{end}}' "$ope45_cid")" == open-transit-tests-ope45_postgres_test_data ]]
[[ -z "$(docker port "$ope45_cid")" ]]
[[ "$(ope45_psql postgres -qAtc "SELECT NOT EXISTS (SELECT FROM pg_database WHERE datname='open_transit')")" == t ]]
```

### 2. Provisionamento, instalação e grants de fixtures

Relançar o bloco conserva o marcador e as credenciais já provisionadas. Um marcador existente diferente bloqueia a continuação. Não colar senhas em comandos nem usar `set -x`. Os grants de fixtures abaixo se aplicam apenas aos dois bancos descartáveis.

```bash
{
  printf '\\set laravel_password %s\n' "$(cat "$TEST_PG_LARAVEL_PASSWORD_FILE")"
  printf '\\set processor_password %s\n' "$(cat "$TEST_PG_PROCESSOR_PASSWORD_FILE")"
  cat <<'SQL'
SELECT format('CREATE ROLE ot_test_ope45_laravel LOGIN PASSWORD %L', :'laravel_password')
WHERE NOT EXISTS (SELECT FROM pg_roles WHERE rolname='ot_test_ope45_laravel') \gexec
SELECT format('CREATE ROLE ot_test_ope45_processor LOGIN PASSWORD %L', :'processor_password')
WHERE NOT EXISTS (SELECT FROM pg_roles WHERE rolname='ot_test_ope45_processor') \gexec
SELECT 'CREATE DATABASE open_transit_schema_test'
WHERE NOT EXISTS (SELECT FROM pg_database WHERE datname='open_transit_schema_test') \gexec
SQL
} | ope45_psql postgres -q

for db in open_transit_schema_test open_transit_test; do
  ope45_psql "$db" -q -v cluster_id="$OPE45_TEST_CLUSTER_ID" <<'SQL'
CREATE SCHEMA IF NOT EXISTS test_control;
CREATE TABLE IF NOT EXISTS test_control.cluster_identity (
  singleton boolean PRIMARY KEY CHECK (singleton),
  cluster_id text NOT NULL,
  purpose text NOT NULL
);
INSERT INTO test_control.cluster_identity VALUES (true, :'cluster_id','open-transit-tests')
ON CONFLICT (singleton) DO NOTHING;
REVOKE ALL ON SCHEMA test_control FROM PUBLIC;
REVOKE ALL ON test_control.cluster_identity FROM PUBLIC;
GRANT USAGE ON SCHEMA test_control TO ot_test_ope45_laravel,ot_test_ope45_processor;
GRANT SELECT ON test_control.cluster_identity TO ot_test_ope45_laravel,ot_test_ope45_processor;
SQL
  [[ "$(ope45_psql "$db" -qAtc "SELECT cluster_id FROM test_control.cluster_identity WHERE singleton AND purpose='open-transit-tests'")" == "$OPE45_TEST_CLUSTER_ID" ]]
done

if [[ ! -f mobility_backend/vendor/autoload.php ]]; then
  (cd mobility_backend && composer install --no-interaction --prefer-dist --no-scripts)
fi
ope45_compose --profile tools --profile provision build schema-tools laravel-tests processor-tests
for db in open_transit_schema_test open_transit_test; do
  ope45_compose run --rm --no-deps -e "PGSQL_DATABASE=$db" -e TEST_PG_EXECUTE=1 -e TEST_PG_PROVISION=1 \
    schema-tools php artisan schema:install-postgresql --force
  [[ "$(ope45_psql "$db" -qAtc "SELECT count(*) FROM public.migrations WHERE migration ~ '^2026_10_25_00001[4-7]_'")" == 4 ]]
done

ope45_psql open_transit_schema_test <<'SQL'
GRANT mobility_app,mobility_importer TO ot_test_ope45_laravel;
GRANT SELECT ON public.migrations TO ot_test_ope45_laravel;
GRANT INSERT ON public.lines,public.bus_stops,public.stop_source_references,public.line_stop_sources,public.bus_stop_line TO ot_test_ope45_laravel;
GRANT UPDATE (origin_lat,origin_lng,headsign_primary_to_secondary,headsign_secondary_to_primary) ON public.lines TO ot_test_ope45_laravel;
GRANT UPDATE (gtfs_direction_id,pattern_id) ON public.line_route_mappings TO ot_test_ope45_laravel;
SQL
ope45_psql open_transit_test <<'SQL'
GRANT mobility_importer TO ot_test_ope45_processor;
GRANT INSERT ON public.lines TO ot_test_ope45_processor;
GRANT USAGE ON SEQUENCE public.lines_id_seq TO ot_test_ope45_processor;
SQL
```

### 3. Fixture e suítes sequenciais

```bash
ope45_psql open_transit_schema_test -v cluster_id="$OPE45_TEST_CLUSTER_ID" \
  < mobility_backend/tests/PostgreSQL/fixtures/operational_pattern_approvals.sql

ope45_compose run --rm --no-deps -e TEST_PG_EXECUTE=1 processor-tests \
  go test ./internal/integration -run '^TestStudioOperationalApprovalLifecycle$' -count=1
ope45_compose run --rm --no-deps -e TEST_PG_EXECUTE=1 processor-tests \
  go test ./internal/gtfsstudio ./internal/sptrans ./internal/valkey_cache -skip '^TestPredictionLua' -count=1

ope45_laravel() {
  ope45_compose run --rm --no-deps -e TEST_PG_EXECUTE=1 laravel-tests \
    php vendor/bin/phpunit --configuration phpunit.postgresql.xml "$@"
}
ope45_laravel --filter 'test_connection_extension_migration_history_and_primary_keys|JourneyPatternContractTest|OperationalStopRepositoryTest'
ope45_laravel --filter 'GtfsStudioTest|PassengerLineSemanticsTest|DerivedJourneyPatternPreviewTest|VehicleProgressServiceTest|AnchoredEtaEstimatorTest|OfficialPredictionEtaTest|ValkeyPredictionSnapshotTest' tests
```

A aprovação exige que as suítes selecionadas rodem sem falhas nem skips de isolamento. Os testes Lua que exigem uma instância Valkey própria ficam fora deste executor PostgreSQL. A preservação das chaves e do fluxo de GPS/ETA é coberta pelos testes Laravel com Redis simulado. Conferir no ciclo Go: confirmação e evento atômicos, repetição sem nova revisão, conflito sem alteração do original, revogação e leitura seguinte com disponibilidade correta. No Laravel: ator autenticado e autorização, erro 409 preservado, geometria e sequência da versão exata, preview não oficial, SL1/SL2 preservados, GPS sem mapping e ETA oficial dependente da cadeia CP e da previsão válida.

### 4. Ensaio de reversão e reinstalação

O ensaio abaixo roda apenas no banco Laravel do projeto isolado. As quatro versões são removidas e reinstaladas na ordem de dependência dentro de uma transação. O rollback externo restaura dados, grants e histórico de migrations. Este caminho evita executar um subcomando `migrate:rollback` que o executor de provisionamento não autoriza.

```bash
ope45_sql=mobility_backend/database/postgresql/sql
{
  printf 'BEGIN;\n'
  for migration in operational_vehicle_progress_geometry operational_journey_pattern_geometry studio_operational_pattern_decisions operational_pattern_approvals; do
    cat "$ope45_sql/$migration.down.sql"
  done
  cat <<'SQL'
DO $$
BEGIN
 IF to_regclass('ingest.operational_pattern_approval_events') IS NOT NULL
  OR to_regclass('gtfs.operational_journey_patterns') IS NOT NULL
  OR to_regclass('gtfs.operational_journey_pattern_paths') IS NOT NULL
  OR to_regclass('gtfs.operational_journey_pattern_occurrences') IS NOT NULL
  OR to_regprocedure('ingest.latest_operational_pattern_decision(bigint)') IS NOT NULL
  OR to_regclass('gtfs.active_journey_patterns') IS NULL THEN
  RAISE EXCEPTION 'Reversal left unexpected objects';
 END IF;
END $$;
SQL
  for migration in operational_pattern_approvals studio_operational_pattern_decisions operational_journey_pattern_geometry operational_vehicle_progress_geometry; do
    cat "$ope45_sql/$migration.up.sql"
  done
  cat <<'SQL'
DO $$
BEGIN
 IF NOT has_table_privilege('mobility_app','gtfs.operational_journey_pattern_paths','SELECT')
  OR has_table_privilege('mobility_app','ingest.operational_pattern_approval_events','SELECT')
  OR has_table_privilege('mobility_importer','ingest.operational_pattern_approval_events','INSERT')
  OR NOT has_function_privilege('mobility_importer','ingest.latest_operational_pattern_decision(bigint)','EXECUTE')
  OR has_function_privilege('mobility_app','ingest.latest_operational_pattern_decision(bigint)','EXECUTE') THEN
  RAISE EXCEPTION 'Unexpected runtime privileges after reinstallation';
 END IF;
END $$;
ROLLBACK;
SQL
} | ope45_psql open_transit_schema_test
```

### 5. Homologação da cobertura em cópia descartável

Usar uma cópia autorizada que preserve os IDs operacionais, separada dos dois bancos de fixtures e do servidor ativo. O administrador do ambiente deve fornecer host, porta e usuário de **leitura** dessa cópia, com acesso às tabelas e views que o diagnóstico reporta. O banco da cópia deve se chamar `open_transit_ope45_rehearsal`. O comando abaixo cria um serviço libpq local sem senha. Deixar o psql solicitar a senha quando necessário ou usar um arquivo `.pgpass` protegido. Verificar o endereço e o banco retornados antes de continuar.

```bash
export OPE45_DIAG_PGSERVICE=ope45-rehearsal
export PGSERVICEFILE="$(mktemp)"
read -r -p 'Host da cópia isolada: ' ope45_host
read -r -p 'Porta da cópia isolada: ' ope45_port
read -r -p 'Usuário de leitura da cópia: ' ope45_reader
[[ -n "$ope45_host" && "$ope45_port" =~ ^[0-9]+$ && -n "$ope45_reader" ]]
printf '[%s]\nhost=%s\nport=%s\ndbname=open_transit_ope45_rehearsal\nuser=%s\n' \
  "$OPE45_DIAG_PGSERVICE" "$ope45_host" "$ope45_port" "$ope45_reader" > "$PGSERVICEFILE"
ope45_diag() {
  PGOPTIONS='-c default_transaction_read_only=on' psql -X -v ON_ERROR_STOP=1 \
    "service=$OPE45_DIAG_PGSERVICE" "$@"
}
ope45_diag -c 'SELECT current_database(),inet_server_addr(),inet_server_port(),current_user'
[[ "$(ope45_diag -qAtc "SELECT current_database()='open_transit_ope45_rehearsal'")" == t ]]

ope45_evidence="$(mktemp -d)"
ope45_report=mobility_backend/database/postgresql/diagnostics/operational_pattern_eligibility.sql
# Antes das migrations e de toda aprovação na cópia.
ope45_diag -qAt -v snapshot=1 -f "$ope45_report" > "$ope45_evidence/baseline.json"
```

Depois de aplicar as migrations na cópia isolada, capturar o relatório pré-aprovação. A instalação não deve alterar nenhuma linha confirmada, estado do feed 5, ponteiro ou geração.

```bash
ope45_diag -qAt -v snapshot=1 -f "$ope45_report" > "$ope45_evidence/migrado.json"
cmp "$ope45_evidence/baseline.json" "$ope45_evidence/migrado.json"
ope45_diag -f "$ope45_report" > "$ope45_evidence/antes.txt"
```

Verificar o relatório antes de habilitar o leitor. `original_coverage_regression` bloqueia o corte. Para `derived_requires_reconciliation`, conferir o mapping, pai e evidência histórica da associação. Se precisar preservar um derivado homologado, reconciliar na cópia via decisão administrativa explícita. Qualquer conflito ou identidade sem evidência suficiente bloqueia a ativação até revisão. O valor histórico de 905 é referência. A preservação usa o baseline da cópia por ID, identidade, status e vigência.

Somente na cópia, com o mantenedor autenticado e com revisão vigente, testar os derivados da 1012-10. Confirmar a identidade real antes de decidir. As referências são feed 5, linha 10/pattern 6768 (`1.1`) e linha 9/pattern 6769 (`1.2`). Após cada aprovação, o GET administrativo deve retornar a revisão registrada, `publication_status: inactive` e `operationally_available: true`. Journey Patterns deve mostrar o percurso oficial da linha correta na primeira leitura seguinte. Verificar GPS e precedência do Stop Progress, cadeia de CP e ETA apenas quando os vínculos e a previsão estiverem válidos. A aprovação não cria vínculos de CP nem altera coordenadas do catálogo.

Capturar os resultados abaixo nos momentos indicados. Revogar apenas os mappings alvo na cópia, com nova revisão e evidência de reversão. O GET administrativo deve retornar `revoked`, revisão incrementada e disponibilidade falsa. Na leitura seguinte o derivado deve sair da resposta oficial, enquanto GPS e os percursos anteriores continuam disponíveis conforme o baseline.

```bash
# Depois das duas aprovações na cópia.
ope45_diag -qAt -v snapshot=1 -f "$ope45_report" > "$ope45_evidence/aprovado.json"
ope45_diag -f "$ope45_report" > "$ope45_evidence/aprovado.txt"
```

Executar as duas revogações na cópia e conferir as revisões pelo GET antes de seguir.

```bash
# Após as duas revogações na cópia.
ope45_diag -qAt -v snapshot=1 -f "$ope45_report" > "$ope45_evidence/revogado.json"
ope45_diag -f "$ope45_report" > "$ope45_evidence/revogado.txt"

python3 - "$ope45_evidence" <<'PY'
import json
import sys
from pathlib import Path

root = Path(sys.argv[1])
before, approved, revoked = (json.loads((root / f"{stage}.json").read_text())
                            for stage in ("baseline", "aprovado", "revogado"))
targets = {(5, 10, 6768), (5, 9, 6769)}
def key(row):
    return row["feed_version_id"], row["line_id"], row["pattern_id"]

original = {row["id"]: row for row in before["mappings"]}
assert original[903]["line_id"] == 18 and original[903]["pattern_id"] == 6
assert original[904]["line_id"] == 1750 and original[904]["pattern_id"] == 1477
assert before["feed5"]["state"] == "ready"
for phase in (approved, revoked):
    rows = {row["id"]: row for row in phase["mappings"]}
    assert all(rows.get(i) == prev for i, prev in original.items()), "mapping anterior alterado"
    assert {key(row) for i, row in rows.items() if i not in original} <= targets, "mappings novos fora do recorte"
    assert targets <= {key(row) for row in rows.values()}, "mapping alvo ausente"
    assert phase["publications"] == before["publications"], "ponteiro ou geração alterados"
    assert phase["feed5"] == before["feed5"], "estado do feed 5 alterado"
assert approved["mappings"] == revoked["mappings"], "revogação alterou os mappings confirmados"
print(f"Baseline preservado: {len(original)} mappings, incluindo #903 e #904.")
PY
```

Revisar os relatórios `antes.txt`, `aprovado.txt` e `revogado.txt` para confirmar a entrada e a saída das linhas 9 e 10 da view. A comparação de registros comprova integridade dos mappings e da publicação. As respostas registradas das APIs na cópia comprovam elegibilidade, progresso e auditoria da revisão.
