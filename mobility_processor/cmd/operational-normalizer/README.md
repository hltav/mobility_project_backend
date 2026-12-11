# Normalizador operacional experimental

Executar na raiz do repositório, em Bash. A entrada é o diretório GTFS derivado OPE-38 e os snapshots offline do mesmo feed. O relatório JSON contém uma entrada por linha operacional, agrupável por código. O classificador usa o fingerprint do importador para contar patterns. Para circuitos compartilhados combina identidade do candidato, fechamento por Stop ID, passagem por parada interior distinta e destinos e sentidos operacionais distintos. Circuitos abertos ou fechamentos em plataformas diferentes podem ficar ambíguos. Uma configuração explícita com identidade verificável permite estudar cortes também em viagens abertas.

```bash
cd mobility_processor
diag=../../diagnostics/2026-11-27-feed1
work=$(mktemp -d)
tool=cmd/operational-normalizer
jq -nc -f "$tool/snapshot.jq" \
  "$diag"/ope39-text-shadow-geography-feed1.ndjson \
  "$diag"/ope39-publicacao-piloto-*.json \
  "$diag"/publicacao-*/manifesto-*.json > "$work/confirmed.json"
jq -e 'length == 902' "$work/confirmed.json" || exit 1

inputs=(--gtfs data/sptrans_gtfs_ope38_derived
        --catalog "$diag/ope39-text-shadow-feed1.json"
        --confirmed "$work/confirmed.json"
        --decisions "$diag"/publicacao-*/selecao.json)

go run ./cmd/operational-normalizer classify "${inputs[@]}" > "$work/catalog.json"
jq 'group_by(.classification) | map({class:.[0].classification, lines:length})' "$work/catalog.json"
jq '.[] | select(.code=="1014-10" or .code=="1015-10" or .code=="1016-10")
    | {code,line_id,cl,sl,classification,trip_count,pattern_count,publication_evidence}' "$work/catalog.json"

go run ./cmd/operational-normalizer generate "${inputs[@]}" \
  --config "$tool/examples/1014-10.json" --out "$work/experimental"
jq '.derived_patterns[] | {derived_pattern_code,origin_stop_id,destination_stop_id,
    length_m,frequency_offset_seconds,occurrences:(.original_sequences_in_local_order|length)}' \
  "$work/experimental/manifest.json"
go test ./cmd/operational-normalizer
```

A verificação de 902 é específica desse snapshot. Para outro catálogo, usar seu inventário confirmado completo e contemporâneo. O CLI protege linhas e patterns presentes nesse inventário, incluindo vínculos integrais de rota. As decisões históricas enriquecem o relatório. A associação experimental vem exclusivamente da configuração. O CLI não se conecta ao banco.

## Saídas

O diretório novo contém `gtfs/` e `manifest.json`. A preparação do importador verifica a entrada e a saída, incluindo chaves GTFS, sequências e horários. O manifesto registra os checksums, configuração, evidência, fingerprint original e cada viagem derivada. A posição 1 do vetor de sequências originais corresponde à sequência local 1. O ID textual do shape inclui versão, checksum e código lógico. O da trip inclui também a trip de origem. Os IDs numéricos internos são atribuídos pelo importador em uma eventual importação separada.

As âncoras são números de vértices existentes e crescentes. Os segmentos devem cobrir integralmente a sequência original de paradas e o shape com fronteiras adjacentes. Cada trip com o mesmo fingerprint recebe o corte preservando seu serviço e horários. A fronteira é compartilhada. Os shapes originais ficam disponíveis para outras viagens. A distância de origem, se fornecida, é deslocada pela medida do primeiro vértice, conservando a unidade. O comprimento em metros é calculado sobre as arestas. Campos de distância ausentes permanecem vazios. O letreiro da trip derivada fica vazio, a origem e o destino vêm das ocorrências e o direction_id GTFS permanece o da fonte.

O deslocamento das janelas de frequência é a diferença entre a partida inicial do trecho e a partida inicial da viagem original. Intervalos, exact_times e horários acima de 24h são preservados. O programa recusa fronteiras sem horários de extremidade, referências de pattern indistinguíveis pelos metadados disponíveis e arquivos fora do perfil tratado, como transfers.txt e translations.txt, que poderiam referenciar a viagem removida.

## Revisão do piloto

A configuração 1014-10 usa a hipótese visual da ocorrência 41 e vértice 580, ainda sem confirmação por GPS. As duas pernas experimentais têm 41 e 40 ocorrências, 580 e 573 vértices, aproximadamente 15.016 m e 15.047 m e deslocamentos de frequência de 0 e 3.320 segundos. Para 1015-10 o relatório identifica candidatura e nenhum corte está configurado. Para 1016-10 a linha 17 tem confirmação no inventário e a linha 18 tem candidato independente com evidência temporal insuficiente.

A publicação futura requer um feed isolado, correspondência dos 902 vínculos existentes por identidade externa e fingerprint com os novos IDs, revalidação de direção, variante e vigência, comparação de cobertura e revisão GPS dos derivados. O diretório produzido serve para inspeção e importação isolada.

Para execução Docker do serviço e ferramentas de GTFS, consulte o [guia do Processor](../../../PROCESSOR.md).
