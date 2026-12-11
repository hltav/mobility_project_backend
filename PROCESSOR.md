# Processor Go

O Processor coleta posições da SPTrans de forma assíncrona, mantém snapshots no Valkey e usa PostgreSQL/PostGIS para o catálogo operacional e GTFS. O serviço HTTP em `cmd/server` atende o Laravel Go pela rede Docker em `http://processor:8080` e publica a porta `8080` no host. Clientes no host acessam a API Laravel Go em `http://127.0.0.1:8000`.

## Operação Docker

Na raiz, use `docker compose logs -f processor` para acompanhar o serviço e `docker compose up -d --build processor` para reconstruí-lo e iniciá-lo após revisão. O módulo `docker/compose.processor.yml` usa `dockerfiles/processor.Dockerfile` com contexto na raiz.

- `SPTRANS_API_TOKEN` e `SPTRANS_API_BASE_URL` configuram o acesso à SPTrans. `SPTRANS_PREDICTIONS_ENABLED=true` inicia o worker de [previsões](mobility_processor/internal/predictions/README.md).
- `PGSQL_*` e `VALKEY_*` configuram os serviços internos.
- `PROCESSOR_ADMIN_TOKEN` protege rotas administrativas. Mantenha a credencial no servidor.
- `GTFS_STUDIO_ENABLED` habilita o Studio no Processor. `GTFS_STUDIO_SOURCE_DIR` aponta para o diretório de entrada existente no host, montado em `/gtfs-studio/source` somente para leitura e sem criação automática.
- `PROCESSOR_STOPS_ALLOWED_CLS` define o conjunto explícito de CLs para [coleta em lote](mobility_processor/internal/api/STOPS-BATCH30.md). Preserve a lista vazia até definir um lote aprovado.

O [catálogo](mobility_processor/internal/api/CATALOG-SYNC.md) e as operações administrativas são acionados explicitamente. A publicação GTFS e os comandos de schema permanecem manuais.

## Ferramentas GTFS

```sh
docker build -f dockerfiles/processor.Dockerfile --target gtfs-runner -t open-transit-gtfs-runner:local .
docker run --rm --network none open-transit-gtfs-runner:local gtfsinspect --help
docker run --rm --network none open-transit-gtfs-runner:local gtfsimport --help
docker run --rm --network none \
  --mount "type=bind,src=${GTFS_DIR:?Informe o diretório GTFS existente},dst=/gtfs,readonly" \
  open-transit-gtfs-runner:local gtfsinspect --data-dir /gtfs
```

Defina `GTFS_DIR` com o caminho absoluto de um diretório GTFS existente para inspecioná-lo sem conexão de rede. O target contém `gtfsinspect` e `gtfsimport`. A importação exige entrada GTFS, destino PostgreSQL e permissões selecionados explicitamente. O wrapper aceita `PGSQL_PASSWORD_FILE` para ler a senha de um arquivo montado.

## Testes

Use `go test ./...` em `mobility_processor/` para a suíte de desenvolvimento. Para PostgreSQL, siga o [guia do executor isolado](docs/POSTGRESQL-TEST-EXECUTORS.md).
