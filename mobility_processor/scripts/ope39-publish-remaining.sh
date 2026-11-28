#!/usr/bin/env bash
# Manual feed-1 publication. Use the same PostgreSQL connection as the pilot.
set -euo pipefail
umask 077
cd "$(dirname "$0")/.."
: "${OPE39_ACTOR:?Export the operator reference}"
evidence=${OPE39_EVIDENCE_DIR:-"$HOME/Projects/OPEN_TRANSIT/diagnostics/2026-11-27-feed1"}
run=$(mktemp -d "$evidence/publicacao-XXXXXXXX")
printf 'Planos e manifestos: %s\n' "$run"
publish=(go run -mod=readonly ./cmd/gtfs-mapping-publish)
scope=(--evidence-dir "$evidence" --feed-version 1 --limit 100)

"${publish[@]}" "${scope[@]}" > "$run/selecao.json"
# Freeze the remaining IDs once. The three historical lines and pilot are out of scope.
jq -er '
  [.decisions[] | select(.status == "eligible") | .line_id
   | select(. != 1 and . != 735 and . != 736 and . != 17)] | sort | unique
  | if length > 898 then error("selecao excede os 898 restantes") else . end
' "$run/selecao.json" > "$run/ids.json"
jq -r '. as $ids | range(0; length; 100) as $i | $ids[$i:$i+100] | join(",")' \
  "$run/ids.json" > "$run/lotes.txt"

batch=0
while IFS= read -r ids; do
  batch=$((batch+1))
  plan="$run/plano-$batch.json"
  args=("${scope[@]}" --line-ids "$ids")
  "${publish[@]}" "${args[@]}" > "$plan"
  jq '{plan_sha256, selection:.plan.selection, counts,
       lote:[.plan.batch[] | {line_id,cl,sl,code,route_id,pattern_id,gtfs_direction_id}]}' "$plan"
  if jq -e '.plan.batch | length == 0' "$plan" >/dev/null; then continue; fi
  sha=$(jq -er '.plan_sha256' "$plan")
  printf 'Lote %d: digite PUBLICAR para aprovar este SHA, ou Enter para encerrar: ' "$batch" >/dev/tty
  IFS= read -r answer </dev/tty
  [[ $answer == PUBLICAR ]] || exit 0
  "${publish[@]}" "${args[@]}" --apply --expect-plan "$sha" --actor "$OPE39_ACTOR" \
    --reason "OPE-39 feed 1, lote $batch aprovado pelo operador" \
    --manifest "$run/manifesto-$batch.json" | tee "$run/resultado-$batch.json"
done < "$run/lotes.txt"
jq 'length' "$run/ids.json" | xargs printf 'Candidatos selecionados no início: %s\n'
