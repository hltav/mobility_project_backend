# Coleta de previsões sob demanda

O runtime em `cmd/server` habilita o worker somente quando
`SPTRANS_PREDICTIONS_ENABLED=true` (valor literal). Ausência, `false` e valores
desconhecidos mantêm a funcionalidade desligada, sem worker nem registro de demanda.

`GET /buses/{CL}` registra somente CL e horário em memória, sem I/O adicional.
Um worker resolve o sentido em `public.lines`, exigindo exatamente um registro
SPTrans com direção 1 ou 2. Ausência, duplicidade, direção inválida ou erro de
consulta impedem a coleta. Não há associação GTFS nem inferência por código.

Política inicial fixa: demanda expira após 2 minutos; até 256 CLs por processo;
um despacho por tick de 1 segundo; intervalo mínimo de despacho por CL de
5 segundos; consulta de identidade com timeout de 2 segundos; uma coleta por vez.
Demandas repetidas atualizam o mesmo registro. Ao atingir a capacidade, novas
linhas são ignoradas até liberar espaço; isso não altera a resposta GPS.

O Collector reutiliza o cliente SPTrans e o cliente Valkey existentes. Continuam
valendo frescor de 20 segundos, retenção de 2 minutos, lease com token, cooldown,
backoff, timeout de 10 segundos e CAS dos snapshots. Falhas do Valkey impedem
chamadas não coordenadas. Erros da coleta não retornam ao handler GPS.
SIGINT/SIGTERM cancelam o worker; o servidor aguarda sua conclusão antes de
fechar PostgreSQL e Valkey. Nenhuma goroutine é criada por linha/requisição.

## Renovação antecipada opcional (OPE-39)

| Variável do Processor | Padrão | Efeito |
| --- | --- | --- |
| `SPTRANS_PREDICTIONS_ENABLED` | Desligado | Habilita o worker apenas com `true`. |
| `SPTRANS_PREDICTIONS_REFRESH_AHEAD` | `0s` | Um snapshot fresco `available` ou `empty` pode ser renovado a partir de `valid_until - REFRESH_AHEAD`. Deve ser de `1ms` até abaixo de `FreshFor` (20 s). |
| `SPTRANS_PREDICTIONS_REFRESH_INTERVAL` | `0s` (usa 20 s após a coleta) | Cooldown a partir da finalização de uma tentativa bem-sucedida que publicou o snapshot. Em modo antecipado, aceita milissegundos inteiros, a partir de 5 s, abaixo de `FreshFor` e até o `MinInterval` do coletor. |

Use durações Go, como `5s` e `14s`. Configure os dois parâmetros juntos para
ativar. Combinações inválidas impedem a inicialização do worker de previsões.
Os parâmetros pertencem ao ambiente do processo Processor. Em implantação com
réplicas que compartilham o Valkey, aplique a mesma política em todas elas.

Uma coleta ainda precisa de demanda, despacho, lease exclusivo e cooldown
encerrado. O cooldown inicial de 20 s protege uma tentativa cujo cleanup não
consiga finalizar. Falhas continuam usando backoff com base de 20 s e teto de
5 min. A nova tentativa mantém o snapshot anterior durante a chamada. Sua
publicação segue o mesmo CAS, inclusive para resultados `empty` e
`provider_error`. `fetched_at`, `valid_until`, os 20 s de frescor e os 120 s de
retenção mantêm sua semântica.

O instante elegível é o mais tardio entre `valid_until - REFRESH_AHEAD` e o fim
do cooldown. A fila do worker, o intervalo de despacho por CL, a resolução do
sentido, a latência e a gravação podem adiar a publicação além do vencimento.
Adote valores autorizados para a carga da SPTrans, considerando todas as linhas
com demanda. O exemplo é para validação controlada e pode aumentar a frequência.

### Comparação operacional

1. Com ambas as durações ausentes ou `0s`, mantenha demanda normal por cerca de
   cinco minutos para um CL/sentido conhecido. Registre `attempt_started_at`,
   `fetched_at`, `valid_until`, `status` e o `PTTL` da chave `:cooldown`.
2. Em ambiente controlado, injete `SPTRANS_PREDICTIONS_REFRESH_AHEAD=5s` e
   `SPTRANS_PREDICTIONS_REFRESH_INTERVAL=14s` e repita sob demanda equivalente.
   Compare o início da sucessora com o fim do cooldown e com `valid_until` da
   anterior. Confira a publicação antes do vencimento quando houver margem e
   confirme que `valid_until - fetched_at` permanece em 20 s.
3. Compare o intervalo e a quantidade de tentativas. Um CL que só produz `empty`
   permite verificar cadência. Para validar o efeito no ETA, repita com um CL que
   tenha previsão oficial para o mesmo veículo e ocorrência em coletas sucessivas.
4. Para voltar à política original, remova as duas durações ou configure `0s`
   em ambas. Cooldowns existentes ainda se aplicam até a expiração.

## Validação manual (não executada pelo Codex)

Na pasta `mobility_processor`, com as dependências locais disponíveis:

```bash
go test ./internal/predictions ./internal/api -count=1 -v
go test -race ./internal/predictions ./internal/api -count=1
go build -o /tmp/ope38-processor ./cmd/server
```

Com as configurações habituais do Processor já fornecidas pelo ambiente:

```bash
# Primeiro validar desligado; encerrar antes de iniciar outra instância.
SPTRANS_PREDICTIONS_ENABLED=false /tmp/ope38-processor
# Ativação explícita, em execução separada após validação:
SPTRANS_PREDICTIONS_ENABLED=true /tmp/ope38-processor
```

Em container, a variável deve ser injetada no ambiente do serviço Processor;
exportá-la somente no host não garante sua transmissão ao container.
Uma consulta ao endpoint existente `/buses/2506` gera demanda para esse CL;
verificar depois o snapshot `sptrans:prediction:v1:cl:2506:sl:1` usando a identidade
operacional efetivamente cadastrada, sem assumir sentido por regra numérica.
Sem demanda por 2 minutos não devem começar novas coletas desse CL. Encerrar com
SIGTERM e verificar a saída do processo. Esses passos habilitados consultam a
SPTrans real e devem ser executados deliberadamente pelo operador.

## Limitações

Demanda é local ao processo e se perde em reinícios. Lease/cache são compartilhados
entre réplicas; a cadência global entre CLs diferentes é por processo. Sob carga,
um único worker pode demorar a atender todas as linhas; este primeiro incremento
prioriza limitar chamadas. Polling exclusivo do Stop Progress ou respostas servidas
inteiramente pelo cache Laravel não renovam a demanda: é necessário que o fluxo
GPS consulte o endpoint Processor existente. O worker não calcula minutos, não
homologa horários brutos e não integra o snapshot ao Laravel.
