# OPE-39 — Janela curta de GPS no Processor

## Resultado e limite da integração

O publicador atual é `internal/api/buses.go`: consulta a posição por CL e grava
`buses:line:<CL>` como array de CachedBusPosition, TTL 60 s. Os campos são prefix,
accessible, captured_at, lat e lng. Cada gravação substitui o snapshot anterior.
Não há ali feed/pattern, projeção along_m, identidade de viagem ou volta.

Portanto, foi implementado **somente o componente isolado** `internal/gpshistory`.
Não está conectado ao handler, ao servidor, PostgreSQL, Valkey ou Laravel.
Nenhuma chave nova, polling, tabela, goroutine permanente ou ETA foi acrescentado.
Os snapshots e estimadores existentes permanecem com seus contratos atuais.

## API interna

```go
New(Options) (*Window, error)
(*Window).Append(Observation, now time.Time) error
(*Window).Snapshot(now time.Time) Snapshot
```

Cada Window pertence a um fluxo acompanhado e contém array fixo de no máximo
duas observações. Não existe mapa global por ônibus. O mutex protege leitura e
atualização concorrentes do mesmo objeto, apenas no processo; não é lease nem
atomicidade distribuída Valkey. Copiar a Window por valor não é suportado.

Observation contém campos JSON alinhados ao estimador PHP: operational_line_id,
sptrans_line_id, sptrans_direction, vehicle_prefix textual, feed_version_id,
pattern_id, gtfs_direction_id nullable, journey_instance_id, lap_index,
observed_at, along_m, shape_length_m, match_status, projection_ambiguous e
lateral_distance_m. IDs são parâmetros; nenhum piloto está fixado no componente.
Timestamps usam time.Time e precisão máxima de microssegundos, compatível com o
contrato PHP. Strings de identidade são limitadas a 128 bytes e preservadas.

O produtor futuro deverá fornecer campos obrigatórios explicitamente e validar
decodificação/proveniência; os tipos Go não comprovam a origem desses valores.
Os campos embutidos Identity são serializados no mesmo nível da observação.
Nullable direction é copiada defensivamente para evitar mutação por referência.

## TTL, rotação e segurança

- TTL configurável por Options, default 90 s, máximo 5 min, medido desde observed_at.
- Expira individualmente no Append/Snapshot; reads e duplicatas não renovam TTL.
- Snapshot.ExpiresAt corresponde à observação mais antiga incluída: não autoriza
  reutilizar o par depois que um dos pontos expirar.
- Limpeza é preguiçosa, sem timers. O dono deve liberar objetos inativos; não há
  garantia de remoção física no relógio nem de retenção em serviço compartilhado.
- MaxGap default 60 s, limitado ao TTL; lacuna maior inicia janela com um ponto.
- Mudança de linha, CL/SL, prefixo, feed/pattern/direção, viagem, volta ou comprimento
  do shape inicia uma janela nova, nunca mistura os contextos.
- Timestamp futuro, expirado, duplicado ou regressivo é recusado. Duplicata com
  conteúdo divergente invalida a janela. Um watermark temporal, também expirável,
  impede resposta antiga de ressuscitar o par após invalidação.
- Exige matched e projeção não ambígua, distâncias finitas e dentro do shape,
  lateral até 100 m. Falta de continuidade ou projeção inválida limpa o par.
- Regressão, salto acima de 1.000 m ou ritmo acima de 25 m/s invalidam o par.
  Limites são configuráveis, com tetos 3.000 m e 40 m/s; não representam ETA.
- Pontos parados podem ser guardados; o estimador PHP continua recusando
  velocidade zero/ruído. O histórico não calcula nem publica velocidade ou ETA.

## Bloqueio de continuidade

journey_instance_id e lap_index precisam vir de um produtor confiável com
evidência explícita de continuidade. Não são gerados de prefixo, CL, horário,
seleção Angular ou reinício do processo. Dois pontos não provam viagem/volta por
si mesmos. O componente verifica os identificadores recebidos, não os autentica
nem transforma igualdade de tokens em prova independente.

Faltam no fluxo GPS atual tanto essa evidência quanto a projeção GTFS no Go.
Não foi criado adaptador ou gravação de histórico sobre identidade presumida.
Qualquer fonte histórica deve ser independente de paradas visíveis/ocultas na
timeline. Ao integrar, validar também origem das medidas PostGIS, publicação e
mapping confirmado, ambiguity e invalidação em loops/retornos/desvios.

## Testes preparados — não executados

Fixtures sintéticas e relógio explícito, sem rede, sleeps ou serviços, cobrem:
primeiro/segundo ponto, rotação, expiração individual, duplicata sem refresh,
troca de todos os identificadores/viagem/volta/shape, regressão temporal/espacial,
conflito de timestamp, projeção inválida, saltos, parado, cópias defensivas,
configuração inválida e concorrência local preservando o mais recente.

```bash
cd mobility_processor
go test ./internal/gpshistory -count=1 -v
go test -race ./internal/gpshistory -count=1
```

Nenhum desses comandos foi executado. Não há teste de persistência compartilhada
porque ela não foi implementada. Os arquivos foram revisados estaticamente.

## Próxima dependência

Definir uma fonte verificável de viagem/volta e um adaptador de projeção com
contexto completo. Depois escolher armazenamento/transporte bounded e expirável,
com atomicidade real entre processos e limite global de janelas, se necessário.
A classe isolada não mantém estados entre réplicas/reinícios e não impõe um
limite global sobre quantos objetos outro código venha a criar.

Somente então preparar consumo pelo Laravel, revalidando frescor/continuidade e
prioridade oficial → âncoras → deslocamento observado → unavailable. O TTL da
janela não substitui a validade da velocidade (15 s no estimador PHP por padrão).
Nenhum contrato público, dado operacional ou diretório de probes foi alterado.
