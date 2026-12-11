# Open Transit

Open Transit reúne a API Laravel Go, o Processor Go e o painel Angular GTFS Studio para operação e consulta de dados de transporte público de São Paulo.

| Componente | Diretório | Documentação |
| --- | --- | --- |
| Laravel Go, backend principal | `mobility_backend_go/` | [Backend Go](BACKEND_GO.md) |
| Processor Go | `mobility_processor/` | [Processor](PROCESSOR.md) |
| Painel administrativo | `mobility_admin_frontend/` | [OpenTransit Admin](mobility_admin_frontend/README.md) |
| Laravel PHP, backend legado | `mobility_backend/` | [Backend PHP](BACKEND.md) |

A API Laravel Go atende clientes em `http://127.0.0.1:8000` e usa PostgreSQL 18/PostGIS e Valkey nas portas internas `5432` e `6379`. O Processor publica a porta `8080`, coleta posições da SPTrans e disponibiliza dados operacionais e GTFS para a API. O painel fala com a API do backend.

## Ambiente Docker

Execute na raiz, com Docker Compose capaz de processar `include`, o `.env` local configurado e os recursos operacionais existentes. O projeto Compose se chama `mobility_project`.

```sh
docker compose config --quiet
docker compose up -d --build
docker compose ps
docker compose logs -f backend-go processor
docker compose up -d --build backend-go processor
docker compose stop backend-go processor
```

O `docker-compose.yml` carrega os módulos de infraestrutura, Laravel Go, Processor e PHP legado em `docker/`. Os três Dockerfiles ficam em `dockerfiles/`, com a raiz como contexto e um único `.dockerignore`. O módulo `docker/compose.test.yml` é um projeto independente, executado com `-f` e um `--env-file` próprio.

O Compose aguarda os health checks do PostgreSQL e Valkey. O backend verifica `/up` na porta interna `8000`. As migrations são operações manuais descritas no [guia do backend Go](BACKEND_GO.md).

A infraestrutura em `docker/compose.infra.yml` usa os volumes existentes `mobility_project_postgres_data` (montado em `/var/lib/postgresql`) e `mobility_project_valkey_data` (montado em `/data`). A rede interna do PostgreSQL é `mobility_project_postgresql`. Os serviços se comunicam pela bridge `mobility_project_mobility`. Os quatro recursos são externos ao ciclo de vida do Compose.

Para iniciar o legado em `http://localhost:8001`, use `docker compose --profile legacy up -d --build backend` após configurar `mobility_backend/.env` e a chave existente do PHP. O PHP escuta na porta `8000` dentro do container.

Use o [projeto PostgreSQL de testes](docs/POSTGRESQL-TEST-EXECUTORS.md) com configuração e segredos dedicados. Os comandos de coleta, catálogo e importação GTFS estão no [guia do Processor](PROCESSOR.md).
