# 🟦 Processor - Documentação Limpa

> Documentação do processor Go do Mobility Project.

---

## 📋 Índice

1. [Visão Geral](#-visão-geral)
2. [Stack Tecnológico](#-stack-tecnológico)
3. [Arquitetura](#-arquitetura)
4. [Estrutura de Diretórios](#-estrutura-de-diretórios)
5. [Setup e Instalação](#-setup-e-instalação)
6. [Variáveis de Ambiente](#-variáveis-de-ambiente)
7. [Comandos Principais](#-comandos-principais)
8. [API Exposta](#-api-exposta)
9. [Fluxo de Sincronização](#-fluxo-de-sincronização)
10. [Consumo pelo Backend](#-consumo-pelo-backend)
11. [Modelo de Dados](#-modelo-de-dados)
12. [Testes](#-testes)
13. [Troubleshooting](#-troubleshooting)

---

## 🎯 Visão Geral

O processor Go é o microserviço responsável por:

- Sincronizar dados da SPTrans
- Processar geocoding e reverse geocoding
- Filtrar linhas e paradas por proximidade
- Oferecer dados para o backend Laravel
- Expor uma API interna leve

Ele é construído como um serviço Go com endpoints HTTP e uma linha de comando para tarefas de sincronização.

---

## 🧠 Stack Tecnológico

- Go 1.26
- `github.com/go-sql-driver/mysql`
- `github.com/joho/godotenv`
- MySQL 8+
- HTTP padrão do Go

---

## 🏗️ Arquitetura

```mermaid
flowchart LR
    SPTrans[SPTrans / OlhoVivo] --> Processor[Processor Go]
    Processor --> MySQL[MySQL Database]
    Processor --> Backend[Backend Laravel]
    Processor -->|logs| Console[Terminal / Logs]

    style SPTrans fill:#f9f,stroke:#333
    style Processor fill:#6cf,stroke:#333,stroke-width:2px
    style MySQL fill:#8ecae6,stroke:#333
    style Backend fill:#ffb703,stroke:#333
    style Console fill:#d8f3dc,stroke:#333
```

---

## 📁 Estrutura de Diretórios

```
mobility_processor/
├── cmd/
│   ├── server/
│   ├── syncsptranslines/
│   ├── syncsptransstops/
│   ├── importgtfsstops/
│   ├── fetchstops/
│   └── geocodelines/
├── internal/
│   ├── api/
│   ├── geocoding/
│   ├── haversine/
│   ├── lines/
│   ├── sptrans/
│   └── stops/
├── data/
├── go.mod
└── go.sum
```

---

## 🔧 Setup e Instalação

### Pré-requisitos

- Go 1.26+
- MySQL 8+
- Git

### Instalação

```bash
cd mobility_processor
go mod download
cp .env.example .env
```

### Compilar

```bash
cd mobility_processor
mkdir -p bin
go build -o bin/server ./cmd/server
go build -o bin/syncsptranslines ./cmd/syncsptranslines
go build -o bin/syncsptransstops ./cmd/syncsptransstops
go build -o bin/importgtfsstops ./cmd/importgtfsstops
go build -o bin/fetchstops ./cmd/fetchstops
go build -o bin/geocodelines ./cmd/geocodelines
```

### Executar serviço HTTP

```bash
cd mobility_processor
export PORT=8080
./bin/server
```

> O servidor lê `PORT` e usa `8080` por padrão se não estiver definido.

---

## ⚙️ Variáveis de Ambiente

```env
DB_HOST=127.0.0.1
DB_PORT=3306
DB_NAME=mobility_project
DB_USER=mobility_user
DB_PASSWORD=mobility_2026

SPTRANS_API_TOKEN=your_sptrans_token_here
SPTRANS_API_BASE_URL=https://api.olhovivo.sptrans.com.br/v2.1

PORT=8080
```

---

## 🧰 Comandos Principais

### `cmd/server`

Inicia o servidor HTTP que expõe a API do processor.

### `cmd/syncsptranslines`

Sincroniza linhas SPTrans por termos em paralelo.

### `cmd/syncsptransstops`

Sincroniza paradas SPTrans e relaciona paradas a linhas.

### `cmd/importgtfsstops`

Importa dados de paradas a partir de arquivos GTFS.

### `cmd/fetchstops`

Busca paradas de forma customizada para importação ou validação.

### `cmd/geocodelines`

Geocodifica linhas e ajusta coordenadas faltantes.

---

## 🌐 API Exposta

O `cmd/server` registra as rotas no package `internal/api`.

### Rotas conhecidas

- `GET /buses/{sptrans_id}` — posições de ônibus por ID SPTrans
- `POST /geocode` — converte endereço em coordenadas
- `POST /reverse` — converte coordenadas em endereço
- `POST /nearby` — filtra linhas próximas com base em endereço e conjunto de linhas
- `POST /sync` — sincroniza dados SPTrans por termos

### Exemplo de uso

#### `POST /geocode`

```json
{
  "address": "Avenida Paulista, 1000"
}
```

#### `POST /reverse`

```json
{
  "lat": -23.561414,
  "lng": -46.655881
}
```

#### `POST /nearby`

```json
{
  "address": "Av. Paulista, 1000",
  "radius_km": 1.0,
  "lines": [
    {"id": 1, "sptrans_id": 33624, "direction_1": "..."}
  ]
}
```

#### `POST /sync`

```json
{
  "terms": ["0", "1", "2"]
}
```

---

## 🔁 Fluxo de Sincronização

### Sincronização de linhas SPTrans

```mermaid
flowchart TD
    CLI[syncsptranslines] -->|termos| Processor[Processor Go]
    Processor -->|autentica| SPTrans[SPTrans API]
    SPTrans -->|retorna linhas| Processor
    Processor -->|upsert| MySQL[MySQL]
    MySQL -->|confirma| Processor
    Processor -->|retorna| CLI
```

### Sincronização de paradas SPTrans

```mermaid
sequenceDiagram
    participant CLI as syncsptransstops
    participant P as Processor
    participant S as SPTrans
    participant DB as MySQL

    CLI->>P: inicia sincronização
    P->>S: GET /Parada/Buscar
    S-->>P: lista de paradas
    P->>DB: upsert paradas
    P->>DB: upsert linha-parada
    DB-->>P: confirmação
    P-->>CLI: finalizado
```

---

## 🔄 Consumo pelo Backend

O backend Laravel consome o processor Go por meio do `ProcessorService`.

```mermaid
sequenceDiagram
    participant B as Backend Laravel
    participant P as Processor Go

    B->>P: POST /geocode
    B->>P: POST /reverse
    B->>P: POST /nearby
    B->>P: POST /sync
    B->>P: GET /buses/{sptrans_id}

    P-->>B: dados processados JSON
```

---

## 🧩 Modelo de Dados

```mermaid
erDiagram
    LINE ||--o{ BUS_STOP_LINE : maps
    LINE ||--o{ BUS : contains
    BUS_STOP ||--o{ BUS_STOP_LINE : belongs_to

    LINE {
      int id PK
      int sptrans_id
      string direction_1
      string direction_2
      decimal lat_1
      decimal lng_1
      decimal lat_2
      decimal lng_2
      string color
    }
    BUS_STOP {
      int id PK
      int sptrans_id
      string name
      decimal latitude
      decimal longitude
    }
    BUS_STOP_LINE {
      int line_id FK
      int bus_stop_id FK
      int order
    }
    BUS {
      int id PK
      int line_id FK
      string vehicle
      decimal latitude
      decimal longitude
      timestamp updated_at
    }
```

---

## 🧪 Testes

### Testes do Go

```bash
cd mobility_processor
go test ./...
```

---

## ⚠️ Troubleshooting

### O servidor não sobe

- Verifique `PORT`
- Confirme `SPTRANS_API_TOKEN`
- Execute `go build` novamente

### Erro de conexão com MySQL

- Valide `DB_HOST`, `DB_PORT`, `DB_USER`, `DB_PASSWORD`
- Teste `mysql -h 127.0.0.1 -u mobility_user -p`

### Endpoint `/geocode` retorna erro

- Verifique se o serviço de geocoding foi inicializado corretamente
- Confira o body JSON enviado

---

## 💡 Observações

- Use `PROCESSOR.md` para entender o microserviço Go e seu contrato com o backend.
- O backend deve tratar falhas de rede e retornar dados seguros ao cliente.
- Mantenha este documento sincronizado com `mobility_processor/internal/api/handler.go` e `mobility_backend/app/Services/ProcessorService.php`.
"""

## GTFS Studio · aprovação operacional de mappings derivados

Rotas internas disponíveis com `GTFS_STUDIO_ENABLED=true` e o Bearer `PROCESSOR_ADMIN_TOKEN`. O Laravel deve preencher `actor` com o ID autenticado convertido em string decimal positiva, aplicando sua autorização administrativa antes de encaminhar o pedido. Os endpoints não publicam feeds.

- `GET /admin/gtfs/operational-mapping-approvals/{id}` consulta o mapping e a última decisão no mesmo snapshot PostgreSQL. Retorna **200** com `data.mapping_id`, `revision`, `decision`, `valid_from`, `valid_until`, `publication_status` e `operationally_available`. Sem evento, a revisão é `0` e decisão e vigência são nulas. Mapping inexistente retorna **404** `operational_mapping_not_found`. IDs inválidos retornam **422** `invalid_operational_mapping_id`. A consulta é somente leitura e usa `Cache-Control: no-store`.
- `POST /admin/gtfs/operational-mapping-approvals` recebe `operational_line_id`, `feed_version_id`, `route_id`, `pattern_id`, `expected_revision`, `actor`, `reason` e `evidence_reference`. `gtfs_direction_id` é opcional e aceita `0`, `1` ou `null`; quando presente, deve corresponder exatamente ao pattern. `valid_until` é opcional, em RFC 3339, e deve ser posterior ao início imediato da aprovação. A criação de uma revisão retorna **201** mesmo quando o mapping já existia.
- `POST /admin/gtfs/operational-mapping-approvals/{id}/revoke` usa o **ID do mapping**. Recebe `expected_revision`, `actor`, `reason` e `evidence_reference`. Retorna **200** e registra uma nova revisão, preservando o mapping e o histórico.
- `expected_revision: 0` representa ausência de decisão anterior. Repetir o último pedido com a revisão anterior e os mesmos valores normalizados retorna **200**, sem novo evento. Um pedido divergente ou superado retorna **409** e, quando lida pelo serviço, informa `current_revision`.
- As respostas bem-sucedidas têm `data` com `mapping_id`, `revision`, `decision` (`approved` ou `revoked`), `actor_reference`, `reason`, `evidence_reference`, `valid_from`, `valid_until`, `recorded_at`, `publication_status` e `operationally_available`. O último campo é calculado pela view PostgreSQL, inclusive em repetição.
- **400** `invalid_request` para JSON inválido ou campos desconhecidos. **401** segue a autorização interna. **404** identifica mapping, feed ou linha ausente. **409** cobre revisão obsoleta, aprovação ausente para revogar, mapping que precisa de revisão ou conflito operacional. `operational_approval_conflict` inclui `existing_mapping_ids`. **422** cobre payload, validade ou identidade incompatível. **429** indica concorrência limite do Studio e **503** indisponibilidade da autorização, do banco ou do serviço.
- A confirmação legada em `POST /admin/gtfs/line-route-mappings` retorna **422** `operational_approval_required` para derivados. A via de aprovação mantém o original vigente e recusa outra aprovação derivada já elegível para a mesma linha ou outra associação confirmada conflitante para o mesmo pattern. Revogar conserva o estado do mapping. Os leitores do passageiro consultam a elegibilidade compartilhada para refletir a decisão.

A migration PostgreSQL 000015 expõe somente funções restritas de leitura da última decisão e registro de um evento a `mobility_importer`. A homologação do fluxo Go usa o executor PostgreSQL isolado com a configuração de teste, após as migrations 000014 e 000015:

```sh
docker compose --env-file "$OPE45_TEST_ENV" -f docker-compose.postgresql-test.yml \
  run --rm --no-deps -e TEST_PG_EXECUTE=1 processor-tests \
  go test ./internal/integration -run '^TestStudioOperationalApprovalLifecycle$' -count=1
```
