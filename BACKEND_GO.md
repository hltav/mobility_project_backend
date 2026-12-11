# Backend principal · Laravel Go

A API em `mobility_backend_go/` usa Laravel for Go. `bootstrap/` registra serviços e migrations. `routes/api.go` define o contrato HTTP. `handlers/`, `services/` e `repositories/` ligam HTTP, regras de aplicação, PostgreSQL/PostGIS, Valkey e Processor.

## Execução e configuração

O serviço padrão `backend-go` está em `docker/compose.backend-go.yml`. Seu build usa `dockerfiles/backend-go.Dockerfile` e o contexto da raiz.

Use `docker compose up -d --build` na raiz, após conferir os recursos do [ambiente Docker](README.md#ambiente-docker). A API usa `http://127.0.0.1:8000` no host e porta `8000` no container. `GET /up` é o health check. O runtime roda como UID/GID 65532, descarta capabilities e encerra com SIGTERM.

| Grupo | Configuração no Compose |
| --- | --- |
| Aplicação | `BACKEND_GO_APP_ENV`, `BACKEND_GO_APP_DEBUG`, `BACKEND_GO_APP_URL`, `BACKEND_GO_APP_KEY` |
| Publicação no host | `BACKEND_GO_BIND_ADDRESS` (padrão `127.0.0.1`) e `BACKEND_GO_PORT` (padrão `8000`) |
| PostgreSQL | `PGSQL_HOST`, `PGSQL_PORT`, `PGSQL_DATABASE`, `PGSQL_USERNAME`, `PGSQL_PASSWORD`, `BACKEND_GO_DB_MAX_CONNECTIONS` |
| Valkey | `VALKEY_HOST`, `VALKEY_PORT`, `BACKEND_GO_REDIS_URL`, `BACKEND_GO_REDIS_DB`, `BACKEND_GO_REDIS_CACHE_DB` |
| Processor | `BACKEND_GO_PROCESSOR_URL`, `PROCESSOR_ADMIN_TOKEN`, `BACKEND_GO_PROCESSOR_CONNECT_TIMEOUT`, `BACKEND_GO_PROCESSOR_HTTP_TIMEOUT` |
| Autenticação | `BACKEND_GO_PASSWORD_PEPPER`, `BACKEND_GO_ARGON2ID_*`, `BACKEND_GO_SANCTUM_TOKEN_PREFIX` |
| GTFS | `BACKEND_GO_GTFS_PREVIEW_ENABLED`, `BACKEND_GO_GTFS_STUDIO_ENABLED`, `BACKEND_GO_GTFS_STUDIO_ADMIN_IDS` |

Preserve o pepper, as chaves e os parâmetros já provisionados. Consulte o [guia do módulo](mobility_backend_go/README.md#senhas-no-backend-go) para o formato dos hashes e as fixtures de autenticação.

## Contrato HTTP

- `POST /api/auth/login` e `POST /api/auth/register` tratam credenciais. Envie o token Sanctum em `Authorization: Bearer …` nas rotas protegidas, incluindo `POST /api/auth/logout`.
- `GET /api/lines` e suas rotas de busca, paradas e ônibus expõem dados das linhas. `/api/favorites` reúne as operações de favoritos.
- `GET /api/v1/lines/{id}/journey-patterns` e `GET /api/v1/lines/{id}/vehicles/stop-progress` expõem percursos e progresso.
- `/api/v1/admin/gtfs` agrupa catálogo, mappings, aprovações e normalizações. O Studio exige ambiente compatível, habilitação e autorização do usuário. A credencial encaminhada ao Processor fica no servidor. Consulte os [contratos do Admin](mobility_admin_frontend/docs/API-CONTRACTS.md).

## Migrations e testes

O startup serve HTTP sem executar migrations. Revise a base e as migrations registradas em `bootstrap/` antes da execução explícita do comando `migrate` do binário, usando a credencial aprovada para DDL. Use um banco descartável para ensaiar a aplicação das migrations.

Execute `go test ./...` em `mobility_backend_go/`. Os testes de integração com banco usam fixtures próprias via socket Unix, descritas no [guia do módulo](mobility_backend_go/README.md). O [Compose PostgreSQL de testes](docs/POSTGRESQL-TEST-EXECUTORS.md) mantém os executores históricos do PHP e do Processor em infraestrutura separada.
