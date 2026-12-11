# 🔴 Backend - Documentação Completa

> Documentação histórica do Laravel PHP, mantido no perfil `legacy` de `docker/compose.backend-php.yml`, com build em `dockerfiles/backend-php.Dockerfile`. O perfil publica o PHP em `http://localhost:8001`, com porta interna `8000`. A configuração legada de callback do Google aponta para `http://localhost:8001/api/auth/google/callback`. Consulte [BACKEND_GO.md](BACKEND_GO.md) para a API principal e o [README](README.md) para a execução atual.

> **Urban Mobility API** — API RESTful robusta construída com Laravel 11 para gerenciar usuários, autenticação e acesso a dados de transporte público de São Paulo em tempo real.

---

## 📋 Índice

1. [Visão Geral](#-visão-geral)
2. [Stack Tecnológico](#-stack-tecnológico)
3. [Arquitetura](#-arquitetura)
4. [Estrutura de Diretórios](#-estrutura-de-diretórios)
5. [Setup e Instalação](#-setup-e-instalação)
6. [Variáveis de Ambiente](#-variáveis-de-ambiente)
7. [Autenticação](#-autenticação)
8. [Models e Relacionamentos](#-models-e-relacionamentos)
9. [Serviços e Lógica de Negócio](#-serviços-e-lógica-de-negócio)
10. [Endpoints Principais](#-endpoints-principais)
11. [Tratamento de Erros](#-tratamento-de-erros)
12. [Testes](#-testes)
13. [Decisões de Design](#-decisões-de-design)

---

## 🎯 Visão Geral

O backend do Mobility Project é uma API RESTful que centraliza toda a lógica de negócio:

- **Autenticação** de usuários via tokens (Sanctum) e OAuth (Google)
- **Gestão de usuários** com integração OAuth
- **Catálogo de linhas** com busca e filtros
- **Posicionamento em tempo real** de ônibus (SPTrans OlhoVivo)
- **Sistema de favoritos** por usuário
- **Geolocalização** de linhas e paradas
- **Caching inteligente** de dados imutáveis

---

## 🚀 Stack Tecnológico

| Componente | Versão | Descrição |
|-----------|--------|-----------|
| **PHP** | 8.3+ | Linguagem principal |
| **Laravel** | 11 | Framework web |
| **MySQL** | 8+ | Banco de dados principal |
| **Redis** | Latest | Cache distribuído (opcional) |
| **Laravel Sanctum** | 4.3+ | Autenticação API |
| **Laravel Socialite** | 5.27+ | OAuth (Google) |
| **Guzzle** | Via Laravel Http | Cliente HTTP para APIs externas |
| **Vite** | 8.0+ | Build tool frontend |
| **Tailwind CSS** | 4.0+ | Utility-first CSS |
| **PHPUnit** | 12.5+ | Framework de testes |
| **Faker** | 1.23+ | Geração de dados fake |

---

## 🧠 Arquitetura

### Modelo de Camadas

O backend segue a arquitetura **Service Layer** com separação clara de responsabilidades:

```
┌─────────────────────────────────────────────────────────┐
│                   HTTP REQUEST                          │
│              (Router: routes/api.php)                   │
└────────────────────────┬────────────────────────────────┘
                         │
                         ▼
┌─────────────────────────────────────────────────────────┐
│                 MIDDLEWARE CHAIN                        │
│    (Auth, CORS, Rate Limiting, Validation)             │
└────────────────────────┬────────────────────────────────┘
                         │
                         ▼
┌─────────────────────────────────────────────────────────┐
│              FORM REQUESTS                              │
│          (Validação de entrada)                         │
│   LoginRequest / RegisterRequest / SearchLineRequest   │
└────────────────────────┬────────────────────────────────┘
                         │
                         ▼
┌─────────────────────────────────────────────────────────┐
│                 CONTROLLERS                             │
│   AuthController / LineController / BusController      │
│   FavoriteController / BusStopController               │
└────────────────────────┬────────────────────────────────┘
                         │
                         ▼
┌─────────────────────────────────────────────────────────┐
│                   SERVICES                              │
│   ┌──────────────────────────────────────────────────┐  │
│   │ AuthService      - Autenticação e registro       │  │
│   │ LineService      - Lógica de linhas              │  │
│   │ BusStopService   - Lógica de paradas             │  │
│   │ ExternalApiService - Integração SPTrans          │  │
│   │ ProcessorService - Integração com Go Processor   │  │
│   └──────────────────────────────────────────────────┘  │
└────────────────┬───────────────────────────────────────┘
                 │
                 ▼
┌─────────────────────────────────────────────────────────┐
│               REPOSITORIES                              │
│   LineRepository / FavoriteRepository / BusRepository  │
└────────────────────────┬────────────────────────────────┘
                         │ (Eloquent ORM)
                         ▼
┌─────────────────────────────────────────────────────────┐
│              ELOQUENT MODELS                            │
│   User / Line / Bus / BusStop / Favorite               │
└────────────────────────┬────────────────────────────────┘
                         │
                         ▼
┌─────────────────────────────────────────────────────────┐
│            DATABASE (MySQL)                             │
└─────────────────────────────────────────────────────────┘
```

### Fluxo de uma Requisição

```
1. Cliente envia POST /api/lines/search?term=100
   ↓
2. Router match (routes/api.php)
   ↓
3. Middleware 'auth:sanctum' valida token
   ↓
4. LineController@search é invocado
   ↓
5. LineService->search() executa lógica
   ↓
6. LineRepository->search() query BD
   ↓
7. Models são retornados como Collection
   ↓
8. DTOs convertem Models para JSON
   ↓
9. Response é serializado e retornado
```

---

## 📁 Estrutura de Diretórios

```
mobility_backend/
├── app/
│   ├── Console/
│   │   └── Commands/              # Comandos Artisan customizados
│   │
│   ├── DTOs/
│   │   ├── BusDTO.php             # Data Transfer Object para Bus
│   │   ├── LineDTO.php            # Data Transfer Object para Line
│   │   └── ...
│   │
│   ├── Http/
│   │   ├── Controllers/
│   │   │   ├── Controller.php      # Base controller
│   │   │   ├── AuthController.php  # Autenticação
│   │   │   ├── LineController.php  # Linhas
│   │   │   ├── BusController.php   # Ônibus
│   │   │   ├── BusStopController.php  # Paradas
│   │   │   ├── FavoriteController.php # Favoritos
│   │   │   └── GeocodingController.php # Geocodificação
│   │   │
│   │   └── Requests/
│   │       ├── LoginRequest.php    # Validação login
│   │       ├── RegisterRequest.php # Validação registro
│   │       ├── SearchLineRequest.php
│   │       └── ...
│   │
│   ├── Models/
│   │   ├── User.php               # Usuário com OAuth
│   │   ├── Line.php               # Linha de ônibus
│   │   ├── Bus.php                # Ônibus (relação com Line)
│   │   ├── BusStop.php            # Parada de ônibus
│   │   ├── Favorite.php           # Linhas favoritas
│   │   └── ...
│   │
│   ├── Repositories/
│   │   ├── LineRepository.php      # Acesso a linhas
│   │   ├── FavoriteRepository.php  # Acesso a favoritos
│   │   └── ...
│   │
│   ├── Services/
│   │   ├── AuthService.php         # Lógica de autenticação
│   │   ├── LineService.php         # Lógica de linhas
│   │   ├── BusStopService.php      # Lógica de paradas
│   │   ├── ExternalApiService.php  # Integração SPTrans
│   │   ├── ProcessorService.php    # Integração Go Processor
│   │   └── ...
│   │
│   └── Providers/
│       └── AppServiceProvider.php  # Service Provider principal
│
├── bootstrap/
│   ├── app.php                     # Bootstrap da aplicação
│   └── providers.php               # Providers registrados
│
├── config/
│   ├── app.php                     # Config geral
│   ├── auth.php                    # Config autenticação
│   ├── cache.php                   # Config cache
│   ├── database.php                # Config banco de dados
│   ├── filesystems.php             # Config storage
│   ├── logging.php                 # Config logging
│   ├── mail.php                    # Config email
│   ├── queue.php                   # Config filas
│   ├── sanctum.php                 # Config Sanctum
│   ├── services.php                # Config serviços externos
│   └── session.php                 # Config sessões
│
├── database/
│   ├── migrations/
│   │   ├── 2024_create_users_table.php
│   │   ├── 2024_create_lines_table.php
│   │   ├── 2024_create_buses_table.php
│   │   ├── 2024_create_bus_stops_table.php
│   │   ├── 2024_create_favorites_table.php
│   │   └── ...
│   │
│   ├── seeders/
│   │   ├── DatabaseSeeder.php
│   │   └── ...
│   │
│   └── factories/
│       ├── UserFactory.php
│       ├── LineFactory.php
│       └── ...
│
├── public/
│   └── index.php                   # Entry point
│
├── resources/
│   ├── css/
│   │   └── app.css                 # CSS principal (Tailwind)
│   │
│   ├── js/
│   │   └── app.js                  # JS principal
│   │
│   └── views/
│       └── ...                     # Views (se houver UI)
│
├── routes/
│   ├── api.php                     # Rotas da API
│   ├── web.php                     # Rotas web (se houver)
│   └── console.php                 # Rotas console
│
├── storage/
│   ├── app/                        # Arquivos da aplicação
│   ├── framework/                  # Arquivos do framework
│   └── logs/                       # Arquivos de log
│
├── tests/
│   ├── TestCase.php                # Base para testes
│   ├── Feature/
│   │   ├── AuthTest.php
│   │   ├── LineTest.php
│   │   └── ...
│   │
│   └── Unit/
│       ├── AuthServiceTest.php
│       ├── LineServiceTest.php
│       └── ...
│
├── vendor/                         # Dependências Composer
│
├── .env                            # Variáveis de ambiente
├── .env.example                    # Exemplo de .env
├── .gitignore                      # Git ignore
├── artisan                         # CLI do Laravel
├── composer.json                   # Dependências PHP
├── composer.lock                   # Lock de dependências
├── package.json                    # Dependências Node
├── package-lock.json               # Lock de dependências Node
├── phpunit.xml                     # Config PHPUnit
├── vite.config.js                  # Config Vite
├── tailwind.config.js              # Config Tailwind
├── README.md                       # Documentação backend
└── ...
```

---

## 🔧 Setup e Instalação

### Pré-requisitos

```bash
# Verificar versões
php -v              # PHP 8.3+
composer --version  # Composer 2.0+
node --version      # Node 18+
mysql --version     # MySQL 8+
```

### Instalação Completa

```bash
# 1. Entrar no diretório backend
cd mobility_backend

# 2. Instalar dependências PHP
composer install

# 3. Criar arquivo .env
cp .env.example .env

# 4. Gerar chave da aplicação
php artisan key:generate

# 5. Executar migrações
php artisan migrate

# 6. Instalar dependências Node
npm install

# 7. Build assets
npm run build

# 8. Iniciar servidor de desenvolvimento
php artisan serve --port=8001
# Acessível em http://localhost:8001
```

### Desenvolvimento com Watch

```bash
# Terminal 1: Servidor Laravel
php artisan serve --port=8001

# Terminal 2: Queue worker (processa jobs)
php artisan queue:listen --tries=1 --timeout=0

# Terminal 3: Logs em tempo real
php artisan pail

# Terminal 4: Vite (rebuilda assets)
npm run dev

# OU tudo junto pelo script Composer:
SERVER_PORT=8001 composer run dev
```

---

## GTFS operacional — fundação da OPE-45

`gtfs.operational_journey_pattern_mappings` retorna uma linha por mapping elegível. Para patterns originais, vale a regra já usada no Journey Patterns: publicação ativa, mapping confirmado e vigente e direção GTFS idêntica, inclusive quando ambas são nulas. Para um pattern registrado como derivado, a view também exige aprovação vigente da identidade exata e a publicação de sua fonte apontando para o pai ou para a versão derivada. Assim, uma versão `ready` pode fornecer um percurso aprovado enquanto o seu feed de origem segue publicado. `publication_status` descreve o feed do mapping, e `eligibility_basis` informa `published_mapping` ou `approved_derivation`. As views `gtfs.active_*` mantêm o contrato de publicação existente.

A tabela `ingest.operational_pattern_approval_events` guarda a sequência de decisões por mapping. O mapping é o vínculo canônico. A versão e o pattern registrados no evento apontam para a derivação imutável, de onde são recuperados fonte, pai, rota e linha/CL/SL. A view revalida a identidade atual da linha, a direção, a linhagem e a publicação. A última revisão governa o mapping, com validade no intervalo `[valid_from, valid_until)`. Uma revisão futura ou expirada não reativa a anterior. Uma revogação é um novo evento e pode ser registrada mesmo quando o mapping perdeu elegibilidade por outra razão.

Na integração futura do Studio, a confirmação e a aprovação devem compartilhar uma transação. Usar a ordem de locks do Studio, revalidar a seleção e registrar revisão esperada + 1 com ator da sessão, motivo e evidência. Uma decisão concorrente deve falhar ou ser reapresentada ao administrador com a revisão atual. Revogar por nova revisão e tratar transições de estado do mapping na mesma transação, evitando reutilizar silenciosamente aprovações anteriores numa reconfirmação. Uma troca de feed deve reconciliar os mappings e aprovações antes de alterar o ponteiro. A publicação e a aprovação mantêm históricos independentes.

A view define elegibilidade para a linha, sem escolher qual pattern usar em Stop Progress ou ETA. Onde houver uma referência operacional existente, a integração deve preservá-la por identidade. Se o contrato legado selecionava pela existência de um único pattern publicado, manter essa seleção enquanto ela for válida. Para alterar uma referência, exigir a identificação explícita do mapping escolhido e uma revisão esperada, mantendo o mapping anterior no histórico. Quando não houver referência inequívoca e existirem múltiplos candidatos elegíveis, expor a ambiguidade ao consumidor. O menor ID, a ordem dos resultados e a aprovação do percurso não definem precedência. Uma futura substituição e sua reversão devem registrar a referência anterior e a posterior na mesma transação da decisão correspondente.

Os papéis `mobility_app` e `mobility_importer` recebem somente leitura da view operacional. O histórico e a view auxiliar são privados. O mecanismo autorizado de escrita e a adaptação dos leitores ficam para as próximas fases. Antes de trocar os leitores, identificar qualquer derivado já publicado sem aprovação nessa estrutura e tratar a migração de sua evidência explicitamente.

A fixture SQL fica em `mobility_backend/tests/PostgreSQL/fixtures/operational_pattern_approvals.sql` e requer o cluster de testes isolado com o marcador existente. Aplicar a migration apenas no banco isolado para a validação e rodar a fixture como proprietário do schema. A fixture testa o contrato e encerra com rollback. O arquivo `mobility_backend/database/postgresql/diagnostics/operational_pattern_eligibility.sql` tem uma modalidade de baseline anterior à migration e uma modalidade de diagnóstico posterior, ambas somente leitura.

---

## PARA O CHAT DO FRONTEND ADMINISTRATIVO — OPE-54

Os endpoints a seguir pertencem ao Laravel e usam Sanctum, flag do Studio, allowlist administrativa e ambiente `local/testing`. Enviar JSON com a autenticação da sessão. O Laravel rejeita `actor` e `actor_reference` no payload e injeta a identidade autenticada ao chamar o Processor. O token do Processor fica no servidor.

| Operação | Método e URL | Campos do JSON |
| --- | --- | --- |
| Consultar decisão | `GET /api/v1/admin/gtfs/operational-mapping-approvals/{id}` | Sem corpo. `{id}` é o ID do mapping. |
| Aprovar | `POST /api/v1/admin/gtfs/operational-mapping-approvals` | `operational_line_id`, `feed_version_id`, `route_id`, `pattern_id`, `expected_revision`, `reason`, `evidence_reference`. Opcionais: `gtfs_direction_id` (`0`, `1` ou `null`) e `valid_until` (RFC 3339 ou `null`). |
| Revogar | `POST /api/v1/admin/gtfs/operational-mapping-approvals/{id}/revoke` | `expected_revision`, `reason`, `evidence_reference`. `{id}` é o ID do mapping. |

IDs e revisão são inteiros JSON. Usar revisão `0` na primeira decisão. Ao repetir uma requisição por falha de comunicação, reenviar a mesma revisão e o mesmo payload. O Go retorna `201` para nova aprovação e `200` para revogação ou repetição idêntica da última decisão. Usar a revisão devolvida como base da decisão seguinte.

A resposta bem-sucedida contém `data.mapping_id`, `revision`, `decision` (`approved` ou `revoked`), `actor_reference`, `reason`, `evidence_reference`, `valid_from`, `valid_until`, `recorded_at`, `publication_status` (`active` ou `inactive`) e `operationally_available` (booleano). Uma aprovação pode resultar em `inactive` e `true` quando o feed do derivado permanece inativo. A revogação retira a disponibilidade sem apagar o mapping.

O Laravel mantém o status e o JSON estruturado do Go. Em `409`, apresentar `current_revision` quando presente e exibir `existing_mapping_ids` nos conflitos aplicáveis. Consultar o mapping pelo GET antes de uma nova decisão. Uma nova tentativa com a revisão atual exige confirmação do administrador. `422` pode conter `errors` de validação do Laravel ou `error` do Go, por exemplo `incompatible_operational_approval`. `401` indica falta de autenticação, `403` indica ausência na allowlist, `404` pode indicar Studio desabilitado, ambiente indisponível ou identidade ausente, `429` indica limite de requisições e `503` indisponibilidade interna. O endpoint legado de confirmação retorna `422 operational_approval_required` para derivados.

A consulta retorna `200` com `data.mapping_id`, `revision`, `decision`, `valid_from`, `valid_until`, `publication_status` e `operationally_available`. Para mapping existente sem decisão, retorna `revision: 0`, `decision: null` e vigência nula. A disponibilidade permanece independente desse estado e pode ser verdadeira para um mapping original publicado. Uma aprovação expirada permanece como última decisão, com disponibilidade falsa. Mapping ausente retorna `404 operational_mapping_not_found`. A autorização é a mesma dos comandos administrativos, e a resposta usa `Cache-Control: no-store`.

### Journey Patterns e reconciliação

`GET /api/v1/lines/{id}/journey-patterns` mantém `contract_version: 1`, `data.patterns` e o motivo legado `no_active_confirmed_pattern` em caso de ausência. Para um derivado oficial de feed inativo, usar `official: true`, `matching_status: confirmed` e `publication_status: inactive`. A view de leitura `gtfs.operational_journey_patterns` carrega geometria e ocorrências a partir da mesma versão elegível e dá leitura ao papel restrito do Laravel. As rotas de preview conservam `official: false`. Stop Progress também usa a elegibilidade compartilhada, com a precedência descrita abaixo.

Aplicar as migrations canônicas até `000016` no ambiente isolado antes de habilitar este leitor. O diagnóstico `mobility_backend/database/postgresql/diagnostics/operational_pattern_eligibility.sql` compara a cobertura publicada antiga com a relação nova. Para cada derivado publicado que apareça nessa diferença, conferir a identidade exata do mapping, a vigência e a evidência histórica. A implantação do leitor deve aguardar a decisão explícita para associações homologadas que precisem continuar visíveis. Registrar a aprovação pelo Studio após revisão administrativa e comparar novamente a cobertura. Nenhuma aprovação é gerada por migration ou pelo leitor. Comparar também os IDs e as vigências de #903 e #904 com o baseline real. Uma diferença envolvendo um mapping original, ou um conflito que impeça reconciliar a cobertura homologada, bloqueia a ativação do leitor até a revisão do caso.

---

## OPE-45 · Stop Progress, CP e ETA

Stop Progress considera o conjunto elegível da linha. Se a resolução publicada anterior identifica um único mapping, só esse mapping pode manter a precedência e precisa continuar elegível. Quando essa referência fica inelegível, o progresso fica indisponível. Sem referência inequívoca anterior, um único mapping elegível pode ser usado. Com múltiplas alternativas, o endpoint retorna `unavailable` com `multiple_confirmed_patterns`, preservando a observação GPS no envelope. O contrato atual não tem seleção administrativa de um pattern primário entre múltiplos candidatos.

A migration `000017` entrega ao papel Laravel a geometria PostGIS e as ocorrências das identidades elegíveis. A projeção verifica mapping, linha, feed e pattern antes de usar a geometria. As paradas usam os IDs, posições e sequências do mesmo feed. A resolução de CP consulta essas ocorrências e mantém os vínculos confirmados entre referência GTFS, parada canônica, CP SPTrans e linha/CL. CP ausente, repetido ou ambíguo não ganha identidade oficial. O ETA ainda exige identidade exata, projeção válida e evidência da previsão atual de CL/SL e prefixo. A coleta de GPS e previsões e os algoritmos de ETA permanecem com seus contratos atuais.

Validar em cluster isolado com as migrations canônicas até `000017`. Depois da comparação da cobertura publicada e dos mappings #903 e #904, conferir o progresso e a disponibilidade de ETA dos derivados da 1012-10 sem alterar o ponteiro da publicação.

---

## OPE-45 · Semântica das linhas e cache

Pesquisa e apresentação usam a identidade SPTrans e os rótulos do catálogo. SL1 mantém TS → TP e SL2 mantém TP → TS. Aprovação e revogação alteram a elegibilidade de um mapping. Os rótulos, a identidade, o código público, as referências de coordenadas e a disponibilidade da linha não dependem desse estado. As futuras correções semânticas persistidas pertencem à OPE-41.

Journey Patterns, Stop Progress, CP e a consulta administrativa leem a elegibilidade diretamente do PostgreSQL. Os GETs oficiais de Journey Patterns e Stop Progress usam `Cache-Control: no-store`, inclusive quando não há resultados. Previews que informam a disponibilidade do mapping também consultam a relação compartilhada; sua geometria continua identificada como preview. Os caches de catálogo guardam metadados SPTrans sem estado de aprovação. O Valkey continua servindo as observações GPS e as previsões do provedor. Nenhuma chave de catálogo, posição ou previsão precisa ser invalidada em aprovação ou revogação.

---

## 🔐 Variáveis de Ambiente

### Variáveis Essenciais

```env
# ===== APP CONFIG =====
APP_NAME=mobility_project
APP_ENV=local                    # local, production
APP_DEBUG=true                   # true em dev, false em prod
APP_KEY=base64:...              # Gerado com php artisan key:generate
APP_URL=http://localhost:8001

# ===== DATABASE =====
DB_CONNECTION=mysql
DB_HOST=127.0.0.1
DB_PORT=3306
DB_DATABASE=mobility_project
DB_USERNAME=mobility_user
DB_PASSWORD=mobility_2026

# ===== CACHE =====
CACHE_STORE=database             # database, redis, file
CACHE_PREFIX=

# ===== SESSION =====
SESSION_DRIVER=database
SESSION_LIFETIME=120             # minutos
SESSION_ENCRYPT=false

# ===== QUEUE =====
QUEUE_CONNECTION=database        # database, redis, sync

# ===== SANCTUM (API TOKENS) =====
# Nenhuma variável necessária - usa BD

# ===== AUTENTICAÇÃO SOCIAL =====
GOOGLE_CLIENT_ID=your_client_id
GOOGLE_CLIENT_SECRET=your_secret
GOOGLE_REDIRECT_URI=http://localhost:8001/api/auth/google/callback

# ===== EXTERNAL API =====
SPTRANS_API_TOKEN=your_sptrans_token
GOOGLE_MAPS_KEY=your_google_maps_key

# ===== URLS =====
LARAVEL_URL=http://localhost:8001
PROCESSOR_URL=http://localhost:3000    # URL do Go Processor

# ===== MAIL (opcional) =====
MAIL_MAILER=log
MAIL_FROM_ADDRESS="hello@example.com"

# ===== LOGGING =====
LOG_CHANNEL=stack
LOG_LEVEL=debug                 # debug, info, notice, warning, error, critical, alert, emergency
```

### Variáveis Recomendadas em Produção

```env
APP_DEBUG=false
APP_ENV=production
CACHE_STORE=redis
SESSION_DRIVER=database
QUEUE_CONNECTION=redis
LOG_CHANNEL=single
```

---

## 🔐 Autenticação

### Estratégias Suportadas

#### 1. **Token-Based (Sanctum)**

```php
// Fluxo de login
POST /api/auth/login
{
    "email": "user@example.com",
    "password": "password123"
}

// Response
{
    "token": "1|abc123xyz...",
    "user": {
        "id": 1,
        "name": "João",
        "email": "user@example.com"
    }
}

// Usar token
Authorization: Bearer 1|abc123xyz...
```

**Vantagens:**

- Stateless
- Seguro contra CSRF
- Funciona com SPAs e apps mobile
- Suporte multi-device (múltiplos tokens por user)

#### 2. **OAuth Google (Socialite)**

```php
// Redirect para Google
GET /api/auth/google

// Google redireciona para
GET /api/auth/google/callback?code=...

// Response
{
    "token": "1|abc123xyz...",
    "user": {
        "id": 1,
        "name": "João Silva",
        "email": "joao@gmail.com",
        "avatar": "https://..."
    }
}
```

**Fluxo:**

1. Cliente redireciona usuário para `/api/auth/google`
2. Google autentica usuário
3. Google redireciona para `/api/auth/google/callback`
4. Backend cria/atualiza usuário no BD
5. Token é retornado

### Middleware Proteção

```php
// routes/api.php
Route::middleware('auth:sanctum')->group(function () {
    // Rotas protegidas aqui
    Route::get('/lines', [LineController::class, 'index']);
});
```

### Logout

```php
POST /api/auth/logout
Authorization: Bearer token

// Response
{
    "message": "Logout realizado com sucesso"
}
```

---

## 📊 Models e Relacionamentos

### User

```php
// Atributos
id          : integer (PK)
name        : string
email       : string (unique)
password    : string (hashed)
google_id   : string (nullable, unique)
avatar      : string (nullable, URL)
created_at  : timestamp
updated_at  : timestamp

// Relacionamentos
favorites() : HasMany       // Linhas favoritas do usuário
tokens()    : HasMany       // Tokens Sanctum
```

### Line

```php
// Atributos
id              : integer (PK)
sptrans_id      : integer (unique)
direction_1     : string     // "Centro" ou similar
direction_2     : string     // "Zona Sul" ou similar
main_stop_1_id  : integer (FK)
main_stop_2_id  : integer (FK)
lat_1           : decimal (nullable)
lng_1           : decimal (nullable)
lat_2           : decimal (nullable)
lng_2           : decimal (nullable)
color           : string (hex)
created_at      : timestamp
updated_at      : timestamp

// Relacionamentos
buses()     : HasMany           // Ônibus nesta linha
stops()     : BelongsToMany     // Paradas desta linha
favoritedBy() : BelongsToMany   // Usuários que favoritaram
```

### Bus

```php
// Atributos (sincronizado em tempo real)
id          : integer (PK)
line_id     : integer (FK)
latitude    : decimal
longitude   : decimal
order       : integer          // Ordem na linha
vehicle     : string (número do veículo)
timestamp   : timestamp
created_at  : timestamp
updated_at  : timestamp

// Relacionamentos
line()      : BelongsTo     // Linha do ônibus
```

### BusStop

```php
// Atributos
id              : integer (PK)
sptrans_id      : integer (unique)
name            : string
latitude        : decimal
longitude       : decimal
created_at      : timestamp
updated_at      : timestamp

// Relacionamentos
lines()     : BelongsToMany    // Linhas que passam nesta parada
```

### Favorite

```php
// Atributos
id          : integer (PK)
user_id     : integer (FK)
line_id     : integer (FK)
created_at  : timestamp

// Relacionamentos
user()      : BelongsTo     // Usuário que favoritou
line()      : BelongsTo     // Linha favoritada
```

### Diagrama ER

```
┌─────────────┐
│    User     │
├─────────────┤
│ id (PK)     │
│ name        │
│ email       │
│ password    │
│ google_id   │
│ avatar      │
└─────┬───────┘
      │
      │ 1:N
      │
      ├──────────────┐
      │              │
      ▼              ▼
┌──────────────┐  ┌──────────────┐
│  Favorite    │  │ ApiToken     │
├──────────────┤  └──────────────┘
│ id (PK)      │
│ user_id (FK) │──┐
│ line_id (FK) │  │
└──────┬───────┘  │
       │          │
       ▼          │
    ┌──────────────┘
    │
    ▼
┌─────────────────┐         ┌──────────────┐
│     Line        │1:N      │    Bus       │
├─────────────────┤◄────────┤──────────────┤
│ id (PK)         │         │ id (PK)      │
│ sptrans_id      │         │ line_id (FK) │
│ direction_1     │         │ latitude     │
│ direction_2     │         │ longitude    │
│ color           │         └──────────────┘
│ lat_1, lng_1    │
│ lat_2, lng_2    │
└────────┬────────┘
         │
         │ M:N
         │
         ▼
    ┌──────────────┐
    │   BusStop    │
    ├──────────────┤
    │ id (PK)      │
    │ sptrans_id   │
    │ name         │
    │ latitude     │
    │ longitude    │
    └──────────────┘
```

---

## 🔧 Serviços e Lógica de Negócio

### AuthService

Responsável por autenticação e autorização.

```php
class AuthService
{
    // Login com credenciais
    public function login(string $email, string $password): array
    
    // Registrar novo usuário
    public function register(array $data): User
    
    // Autenticar com Google
    public function authenticateGoogle(string $code): array
    
    // Logout
    public function logout(User $user): bool
}
```

### LineService

Responsável pela lógica de linhas de ônibus.

```php
class LineService
{
    // Buscar linhas com filtros
    public function search(array $filters): LengthAwarePaginator
    
    // Detalhes de uma linha com ônibus em tempo real
    public function findWithBuses(int $id): ?array
    
    // Linhas próximas ao usuário
    public function nearby(float $lat, float $lng): Collection
    
    // Paradas de uma linha
    public function getStops(int $lineId): Collection
    
    // Posicionamento em tempo real dos ônibus
    private function getBusPositions(int $lineId): array
}
```

### BusStopService

Responsável pela lógica de paradas.

```php
class BusStopService
{
    // Paradas próximas
    public function nearest(float $lat, float $lng, float $radiusKm = 1): Collection
    
    // Paradas próximas com as linhas de cada uma
    public function nearestWithLines(float $lat, float $lng): Collection
    
    // Paradas próximas partindo de um endereço
    public function tripNearest(float $lat, float $lng): Collection
}
```

### ExternalApiService

Integração com APIs externas (SPTrans OlhoVivo).

```php
class ExternalApiService
{
    // Busca ônibus em tempo real na linha
    public function getBusPositions(int $lineSptransId): array
    
    // Busca paradas em tempo real
    public function getStops(int $lineSptransId): array
    
    // Previsão de chegada
    public function getArrivalPrediction(int $stopSptransId, int $lineSptransId): array
}
```

### ProcessorService

Integração com o Go Processor.

```php
class ProcessorService
{
    // Geocodifica um endereço
    public function geocode(string $address): ?GeoLocation
    
    // Reverse geocoding
    public function reverseGeocode(float $lat, float $lng): ?string
    
    // Calcula distância entre dois pontos
    public function distance(float $lat1, float $lng1, float $lat2, float $lng2): float
}
```

---

## 📡 Endpoints Principais

### Autenticação

#### Login

```
POST /api/auth/login
Content-Type: application/json

{
    "email": "user@example.com",
    "password": "password123"
}

Response 200:
{
    "token": "1|abc123xyz...",
    "user": {
        "id": 1,
        "name": "João",
        "email": "user@example.com",
        "avatar": null
    }
}

Response 401:
{
    "message": "The provided credentials are invalid."
}
```

#### Registrar

```
POST /api/auth/register
Content-Type: application/json

{
    "name": "João Silva",
    "email": "joao@example.com",
    "password": "password123",
    "password_confirmation": "password123"
}

Response 201:
{
    "token": "1|abc123xyz...",
    "user": {
        "id": 2,
        "name": "João Silva",
        "email": "joao@example.com",
        "avatar": null
    }
}

Response 422:
{
    "message": "The given data was invalid.",
    "errors": {
        "email": ["The email has already been taken."]
    }
}
```

#### Logout

```
POST /api/auth/logout
Authorization: Bearer 1|abc123xyz...

Response 200:
{
    "message": "Logged out successfully"
}
```

### Linhas

#### Listar todas as linhas

```
GET /api/lines?per_page=15&page=1
Authorization: Bearer token

Response 200:
{
    "data": [
        {
            "id": 1,
            "sptrans_id": 33624,
            "direction_1": "Centro",
            "direction_2": "Zona Sul",
            "main_stop_1": { "id": 1, "name": "Av. Paulista" },
            "main_stop_2": { "id": 2, "name": "Estação 25 de Março" },
            "color": "#FF0000",
            "route": "100-10"
        },
        ...
    ],
    "links": { "first": "...", "last": "..." },
    "meta": { "current_page": 1, "total": 500 }
}
```

#### Buscar linhas

```
GET /api/lines/search?term=100&per_page=15
Authorization: Bearer token

Response 200:
{
    "data": [
        {
            "id": 1,
            "sptrans_id": 33624,
            "direction_1": "Centro",
            "direction_2": "Zona Sul",
            ...
        },
        ...
    ],
    "meta": { "total": 5 }
}
```

#### Detalhes da linha com ônibus em tempo real

```
GET /api/lines/1
Authorization: Bearer token

Response 200:
{
    "line": {
        "id": 1,
        "sptrans_id": 33624,
        "direction_1": "Centro",
        "direction_2": "Zona Sul",
        "main_stop_1": { "id": 1, "name": "..." },
        "main_stop_2": { "id": 2, "name": "..." },
        "color": "#FF0000"
    },
    "buses": [
        {
            "id": 101,
            "vehicle": "70001",
            "latitude": -23.5505,
            "longitude": -46.6333,
            "order": 1,
            "updated_at": "2024-01-15T10:30:00Z"
        },
        ...
    ]
}

Response 404:
{
    "message": "Linha não encontrada"
}
```

#### Linhas próximas (geolocalização)

```
GET /api/lines/nearby?lat=-23.5505&lng=-46.6333&radius=5
Authorization: Bearer token

Response 200:
{
    "data": [
        {
            "id": 1,
            "sptrans_id": 33624,
            "direction_1": "Centro",
            "distance_km": 0.5,
            ...
        },
        ...
    ]
}
```

#### Paradas de uma linha

```
GET /api/lines/1/stops
Authorization: Bearer token

Response 200:
{
    "data": [
        {
            "id": 1,
            "sptrans_id": 1001,
            "name": "Av. Paulista, 1000",
            "latitude": -23.5505,
            "longitude": -46.6333,
            "distance_from_start_m": 0
        },
        ...
    ]
}
```

### Ônibus

#### Posição dos ônibus de uma linha

```
GET /api/lines/1/buses
Authorization: Bearer token

Response 200:
{
    "data": [
        {
            "id": 101,
            "vehicle": "70001",
            "latitude": -23.5505,
            "longitude": -46.6333,
            "order": 1,
            "updated_at": "2024-01-15T10:30:00Z"
        },
        ...
    ]
}
```

### Paradas

#### Paradas próximas

```
GET /api/stops/nearest?lat=-23.5505&lng=-46.6333&radius=1
Authorization: Bearer token

Response 200:
{
    "data": [
        {
            "id": 1,
            "sptrans_id": 1001,
            "name": "Av. Paulista, 1000",
            "latitude": -23.5505,
            "longitude": -46.6333,
            "distance_m": 50,
            "lines": [
                { "id": 1, "sptrans_id": 33624, "direction_1": "Centro" },
                ...
            ]
        },
        ...
    ]
}
```

#### Paradas próximas com trip (partida e destino)

```
GET /api/stops/trip-nearest?lat1=-23.5505&lng1=-46.6333&lat2=-23.5512&lng2=-46.6340
Authorization: Bearer token

Response 200:
{
    "origin_stops": [...],
    "destination_stops": [...]
}
```

### Geocodificação

#### Geocodificar endereço

```
POST /api/geocode
Content-Type: application/json

{
    "address": "Av. Paulista, São Paulo"
}

Response 200:
{
    "latitude": -23.5505,
    "longitude": -46.6333,
    "formatted_address": "Av. Paulista, São Paulo, Brasil"
}

Response 400:
{
    "message": "Endereço não encontrado"
}
```

#### Reverse geocoding

```
GET /api/geocode/reverse?lat=-23.5505&lng=-46.6333
Authorization: Bearer token

Response 200:
{
    "address": "Av. Paulista, 1000, São Paulo"
}
```

### Favoritos

#### Listar favoritos

```
GET /api/favorites
Authorization: Bearer token

Response 200:
{
    "data": [
        {
            "id": 1,
            "line_id": 1,
            "line": {
                "id": 1,
                "sptrans_id": 33624,
                "direction_1": "Centro",
                ...
            },
            "created_at": "2024-01-15T10:30:00Z"
        },
        ...
    ]
}
```

#### Adicionar favorito

```
POST /api/favorites
Authorization: Bearer token
Content-Type: application/json

{
    "line_id": 1
}

Response 201:
{
    "id": 1,
    "user_id": 1,
    "line_id": 1,
    "created_at": "2024-01-15T10:30:00Z"
}

Response 409:
{
    "message": "Linha já está nos favoritos"
}
```

#### Remover favorito

```
DELETE /api/favorites/1
Authorization: Bearer token

Response 204:
```

---

## 🚨 Tratamento de Erros

### Códigos HTTP

| Código | Significado | Exemplo |
| -------- | ----------- | --------- |
| 200 | OK - Requisição bem-sucedida | GET /api/lines |
| 201 | Created - Recurso criado | POST /api/favorites |
| 204 | No Content - Sucesso sem corpo | DELETE /api/favorites/1 |
| 400 | Bad Request - Requisição inválida | JSON malformado |
| 401 | Unauthorized - Token inválido/expirado | Token expirou |
| 403 | Forbidden - Sem permissão | Outro usuário |
| 404 | Not Found - Recurso não existe | GET /api/lines/999 |
| 409 | Conflict - Conflito | Favorito duplicado |
| 422 | Unprocessable Entity - Validação falhou | Email inválido |
| 429 | Too Many Requests - Rate limit | Muitas requisições |
| 500 | Internal Server Error | Erro no servidor |

### Formato de Erro

```json
{
    "message": "Descrição do erro",
    "errors": {
        "field_name": ["Mensagem de validação"],
        "another_field": ["Outro erro"]
    }
}
```

### Exemplos

#### Validação falha

```json
{
    "message": "The given data was invalid.",
    "errors": {
        "email": ["The email field is required."],
        "password": ["The password must be at least 8 characters."]
    }
}
```

#### Recurso não encontrado

```json
{
    "message": "Linha não encontrada"
}
```

#### Não autenticado

```json
{
    "message": "Unauthenticated."
}
```

---

## ✅ Testes

### Estrutura

```
tests/
├── Feature/
│   ├── AuthTest.php          # Testes de autenticação
│   ├── LineTest.php          # Testes de linhas
│   ├── BusTest.php           # Testes de ônibus
│   ├── BusStopTest.php       # Testes de paradas
│   └── FavoriteTest.php      # Testes de favoritos
│
└── Unit/
    ├── AuthServiceTest.php
    ├── LineServiceTest.php
    └── ...
```

### Executar Testes

```bash
# Todos os testes
php artisan test

# Apenas Feature tests
php artisan test --filter Feature

# Apenas Unit tests
php artisan test --filter Unit

# Teste específico
php artisan test tests/Feature/AuthTest.php

# Com coverage
php artisan test --coverage

# Para na primeira falha
php artisan test --stop-on-failure
```

### Exemplo de Teste

```php
// tests/Feature/LineTest.php
use Tests\TestCase;

class LineTest extends TestCase
{
    public function test_can_list_lines()
    {
        $user = User::factory()->create();
        $lines = Line::factory(5)->create();

        $response = $this->actingAs($user)
            ->getJson('/api/lines');

        $response->assertStatus(200)
                 ->assertJsonCount(5, 'data');
    }

    public function test_can_search_lines()
    {
        $user = User::factory()->create();
        Line::factory()->create(['direction_1' => 'Centro']);
        Line::factory()->create(['direction_1' => 'Zona Sul']);

        $response = $this->actingAs($user)
            ->getJson('/api/lines/search?term=Centro');

        $response->assertStatus(200)
                 ->assertJsonCount(1, 'data');
    }
}
```

---

## 🎨 Decisões de Design

### 1. **Arquitetura em Camadas (Service Layer)**

**Decisão:** Separar Controllers → Services → Repositories

**Benefícios:**

- Lógica de negócio centralizada
- Fácil de testar em isolamento
- Reutilização entre endpoints
- Mudanças isoladas por camada

**Trade-off:** Mais arquivos, mais abstração inicial

### 2. **DTOs para Response**

**Decisão:** Usar Data Transfer Objects em vez de serializar Models diretamente

**Benefícios:**

- Controle fino sobre dados expostos
- Validação explícita
- Transformação de dados
- Não expõe relacionamentos sensíveis

### 3. **Sanctum para Autenticação**

**Decisão:** Token stateless ao invés de sessões

**Benefícios:**

- Funciona com SPA e apps mobile
- Escalável horizontalmente
- Multi-device support
- Segurança contra CSRF

### 4. **MySQL como BD Principal**

**Decisão:** Não usar SQLite em produção

**Benefícios:**

- Melhor performance em escala
- Suporte a transações complexas
- Replicação para alta disponibilidade
- Backup e recovery

### 5. **Cache em BD por Padrão**

**Decisão:** Usar banco de dados para cache/session/queue

**Benefícios:**

- Simples de setup
- Sem dependências externas
- Funciona em qualquer ambiente
- Persiste entre restarts

**Upgrade para Production:**

- Cache → Redis
- Queue → Redis
- Session → Redis

---

## 📚 Arquivos de Configuração

### composer.json

Define dependências PHP e scripts de instalação.

### phpunit.xml

Configuração do PHPUnit para testes.

### vite.config.js

Configuração do Vite para build de assets.

### tailwind.config.js

Configuração do Tailwind CSS.

### .env.example

Exemplo de arquivo .env com todas as variáveis necessárias.

---

## 🔗 Relacionados

- [README.md](../README.md) - Visão geral do projeto
- [PROCESSOR.md](../PROCESSOR.md) - Documentação do Processor
- [Documentação Laravel](https://laravel.com/docs)
- [Documentação Sanctum](https://laravel.com/docs/sanctum)
- [Documentação Socialite](https://laravel.com/docs/socialite)

---

## 📞 Suporte

Para dúvidas específicas do backend:

1. Consulte este documento
2. Procure no código os comentários
3. Verifique os testes para exemplos de uso
4. Abra uma issue no repositório
