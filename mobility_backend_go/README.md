# Laravel Go · Open Transit

Consulte o [guia do backend principal](../BACKEND_GO.md) para a arquitetura, o Compose, a configuração e os contratos HTTP. O módulo `docker/compose.backend-go.yml` usa `dockerfiles/backend-go.Dockerfile` com contexto na raiz e publica a API em `http://127.0.0.1:8000`.

<p align="center"><a href="https://laravel.com" target="_blank"><img src="https://raw.githubusercontent.com/laravel/art/master/logo-lockup/5%20SVG/2%20CMYK/1%20Full%20Color/laravel-logolockup-cmyk-red.svg" width="400" alt="Laravel Logo"></a></p>

## About Laravel

Laravel for Go is a full-stack web framework built for ambitious applications. We believe building software should be a productive, rewarding experience from day one. Laravel gives you everything you need out of the box by handling the foundational pieces of modern web development, such as:

- [Simple, fast routing engine](https://laravel.com/go/docs/routing).
- Expressive [request validation](https://laravel.com/go/docs/validation).
- Multiple back-ends for [session](https://laravel.com/go/docs/session) and [cache](https://laravel.com/go/docs/cache) storage.
- Expressive, intuitive [database ORM](https://laravel.com/go/docs/models).
- Database agnostic [schema migrations](https://laravel.com/go/docs/migrations).
- [Robust background job processing](https://laravel.com/go/docs/queues).
- [Concurrent task management](https://laravel.com/go/docs/tasks).
- [Durable, fault-tolerant workflows](https://laravel.com/go/docs/workflows).
- [Real-time event broadcasting](https://laravel.com/go/docs/broadcasting).
- Modern full-stack frontend integration with [Inertia](https://laravel.com/go/docs/inertia).

Laravel is accessible, powerful, and provides tools required for large, robust applications.

## Learning Laravel

Laravel for Go has extensive and thorough [documentation](https://laravel.com/go/docs), making it a breeze to get started with the framework. If you're new to Laravel for Go, start with the [installation guide](https://laravel.com/go/docs/installation).

## Fontes do domínio Open Transit

- O model Eloquent `Bus` só aparece em relacionamentos legados. O endpoint PHP de posições consulta `GET /buses/{sptrans_id}` no Processor. Para o cálculo de progresso, o Processor publica a mesma observação em `buses:line:<CL>` no Valkey. O Go lê esse snapshot com `VehicleProgress.Snapshot`.
- O model Eloquent `SptransLine` só aparece no relacionamento de mapping legado. O Processor grava as identidades SPTrans em `public.lines`, já representada por `models.Line`. Os metadados em `lines:id:<CL>:v2` são cache de exibição. Consulte `mobility_processor/internal/lines/repository.go`, `mobility_processor/internal/api/buses.go` e `mobility_backend/app/Services/ValkeyService.php`.
- `gtfs.stop_times` referencia o stop GTFS pela versão do feed e pela chave interna. O acesso pelo registro legado de paradas passa por `public.stop_source_references`, com referência GTFS confirmada e `legacy_visible`. A consulta de viagens publicadas usa `gtfs.active_stop_times`.

## Senhas no backend Go

Login e cadastro passam os 32 bytes do HMAC-SHA256 da senha ao Argon2id v19. A chave do HMAC são os bytes decodificados de `PASSWORD_PEPPER`. O cadastro exige pelo menos oito caracteres. O hash padrão permanece no formato PHC, com 97 caracteres, e cabe em `public.users.password` (`varchar(255)`). O limite de operações criptográficas vale por processo. A espera por uma vaga respeita o contexto da requisição. Uma operação que já iniciou retém a vaga até terminar.

| Variável | Padrão | Limites |
| --- | ---: | ---: |
| `ARGON2ID_MEMORY_KIB` | 32768 | 19456–65536 |
| `ARGON2ID_ITERATIONS` | 3 | 2–6 |
| `ARGON2ID_PARALLELISM` | 1 | 1–4 |
| `ARGON2ID_SALT_BYTES` | 16 | 16–32 |
| `ARGON2ID_HASH_BYTES` | 32 | 32–64 |
| `ARGON2ID_MAX_CONCURRENT` | 2 | 1–8 |

Defina `PASSWORD_PEPPER` no ambiente ou `BACKEND_GO_PASSWORD_PEPPER` ao usar Compose. Gere uma chave de 32 bytes aleatórios com `openssl rand -hex 32` e armazene a saída de 64 caracteres hexadecimais em um gerenciador de segredos. Injete a mesma chave em todas as instâncias que compartilham a base de usuários e a preserve entre reinicializações e implantações. Mantenha uma cópia recuperável sob controle de acesso, separada do banco. A aplicação recusa a inicialização se a variável estiver ausente ou o formato estiver inválido.

Os parâmetros de Argon2id permanecem no PHC. Tentativas com hash ausente, inválido ou bcrypt executam HMAC e uma derivação simulada antes de receber HTTP 401. Contas com hashes bcrypt ou Argon2id gerados sem pepper precisam redefinir a senha para fazer login no Go.

A perda do pepper torna os hashes existentes inutilizáveis para login. Uma rotação planejada exige redefinir as senhas ou implementar suporte temporário e versionado à chave antiga, com recálculo após autenticação válida. Trocar a variável diretamente invalida o login por senha das contas gravadas com a chave anterior. O código atual usa uma única chave.

O Laravel PHP precisa aplicar HMAC-SHA256 à senha com a mesma chave decodificada e passar os 32 bytes brutos do resultado ao Argon2id no cadastro e na verificação. Configurar apenas `HASH_DRIVER=argon2id` é insuficiente. Os tokens Sanctum permanecem interoperáveis.

### Testes de autenticação

Execute `go test ./services ./tests/feature -run 'TestPasswords|TestPasswordPepperRequiredAtStartup'` para validar a política com fixtures sintéticas. O teste cruzado de formato requer PHP CLI com Argon2id.

`TestPasswordAuthArgon2idHTTP` e `TestSanctumPHPGoInteroperability` usam bancos PostgreSQL descartáveis separados, com as tabelas de usuários e tokens. Configure `SANCTUM_FIXTURE_SOCKET` com o diretório do socket Unix local (`/tmp/open-transit-sanctum.*`, porta 55461) e `SANCTUM_FIXTURE_DB` com o nome do banco de cada execução (prefixo `sanctum_fixture_`). O teste Sanctum também precisa da extensão SQLite para a fixture em memória e de `SANCTUM_PHP_VENDOR` apontando para as dependências PHP do lockfile. Os testes usam um pepper sintético próprio.

Os testes `TestTheAPIReportsLaravelsVersion` e `TestTheWelcomePageRenders` também precisam de PostgreSQL descartável. O helper `laraveltest.RefreshDatabase` usa `DATABASE_URL` e prepara a base de teste. As fixtures locais do catálogo do Studio, dos percursos e do progresso usam, respectivamente, `OPE68_FIXTURE_SOCKET`, `OPE68_JOURNEY_FIXTURE_SOCKET` e `OPE68_PROGRESS_FIXTURE_SOCKET`. Essas suítes exigem um ambiente de testes aprovado e separado da infraestrutura operacional.

## Code of Conduct

In order to ensure that the Laravel community is welcoming to all, please review and abide by the [Code of Conduct](https://laravel.com/docs/contributions#code-of-conduct).

## Security Vulnerabilities

If you discover a security vulnerability within Laravel, please send an e-mail to Taylor Otwell via [taylor@laravel.com](mailto:taylor@laravel.com). All security vulnerabilities will be promptly addressed.

## License

Laravel for Go is open-sourced software licensed under the [MIT license](https://opensource.org/licenses/MIT).
