# Contratos observados do Laravel

A API principal roda em Laravel Go em `http://127.0.0.1:8000`. Para configurar o proxy do Angular e a conta administrativa, consulte o [README do Admin](../README.md). Os registros abaixo descrevem os contratos e verificações de suas respectivas etapas.

Contratos da implementação Laravel e Go lida na branch OPE-39. As rotas administrativas do GTFS Studio estão restritas a ambientes locais e de teste.

## Autenticação administrativa

| Método e caminho | Entrada | Resposta observada |
| --- | --- | --- |
| POST `/api/auth/login` | JSON com `email` válido de até 255 caracteres e `password` de 6 a 100 caracteres. | 200 com `message` e `data.user` / `data.token`; 401 com credenciais inválidas; 422 com `message` e `errors` de validação. |
| POST `/api/auth/logout` | Token Sanctum no header Bearer. Corpo dispensável. | 200 com `message`; 401 sem autenticação. O service revoga todos os tokens da conta. |
| POST `/api/auth/register` | JSON com `name` de 3 a 100 caracteres, `email` único válido de até 255 caracteres, `password` de 6 a 100 caracteres e `password_confirmation`. | 201 com `message` e `data.user` / `data.token`; 422 em erro de entrada. O Admin não chama essa rota. |

O login autentica a conta e não responde com a permissão administrativa. Na fase 2A o Angular confirma o acesso via `GET /api/v1/admin/gtfs/normalizations`, que passa por Sanctum e pela lista `GTFS_STUDIO_ADMIN_IDS`. Um 200 com `data` em formato de lista confirma o acesso, inclusive quando o histórico está vazio. O frontend descarta os registros recebidos nessa verificação.

Falhas na verificação impedem a entrada. Um 403 indica acesso negado, um 404 pode indicar Studio desabilitado e falhas do processor também impedem a confirmação. Quando o Laravel emite um token no login e a autorização falha, o Angular descarta o token sem disparar o logout global da conta. A OPE-40 pode substituir essa dependência do histórico por um contrato dedicado de autorização administrativa.

## Seleção de município e linhas

Na implementação inspecionada, as rotas Laravel não expõem uma listagem de municípios, regiões ou fontes de cobertura. O cadastro canônico de linhas e o cadastro de fontes de feed também não têm um vínculo municipal declarado. O nome do provedor e o nome da fonte não identificam a área de atendimento de uma linha.

| Rota existente | Comportamento observado |
| --- | --- |
| `GET /api/lines` | Lista registros operacionais com Sanctum, ordena por código e usa paginação Laravel em `data` (`data.data` contém os registros). Aceita `term` e `per_page` de 1 a 100, com 15 por padrão. A consulta não faz join com GTFS e abrange linhas sem associação. O filtro é textual e o payload de compatibilidade não expõe município, provedor nem SL. |
| `GET /api/lines/search` | Sincroniza linhas no processor a partir de um termo. O PWA usa esta rota na busca textual e usa `GET /api/lines` na listagem. |
| `GET /api/lines/nearby` | Obtém linhas próximas a um endereço e raio. Não fornece cobertura municipal nem garante a listagem completa. |
| `GET /api/v1/admin/gtfs/routes/{code}` | Consulta GTFS Studio por um código público conhecido, com escopo SPTrans e sem parâmetro municipal. |

Os campos legados `origin` e `destination` de `GET /api/lines` são aliases gerados dos headsigns nos dois sentidos. O catálogo municipal precisa declarar os terminais orientados por registro operacional para que a interface agrupe e rotule os sentidos corretamente.

### PARA O CHAT DO BACKEND

1. **Listagem de municípios.** Disponibilizar leitura autenticada dos municípios cadastrados com ID estável, nome e UF quando disponível. Expor código IBGE se ele já fizer parte do cadastro. Definir a associação entre município e linha, incluindo como identificar linhas que atendem mais de um município.
2. **Catálogo municipal de linhas.** Disponibilizar leitura por ID do município com busca textual opcional por código, origem ou destino. A ausência de termo deve permitir percorrer todo o catálogo, incluindo linhas sem GTFS ou sem normalização, sem sincronização externa e sem carregar geometria. Devolver um grupo por linha pública com identificador estável, código, provedor ou fonte quando necessário para distinguir códigos iguais, origem e destino de exibição e os sentidos operacionais com ID interno, origem, destino, CL e SL quando existentes. Os terminais devem ter semântica explícita para cada sentido.
3. **Paginação e estados.** Definir limite por página e ordem determinística por código público com desempate estável. Preferir paginar por grupo público para que seus sentidos venham juntos. Retornar metadados de continuação, como próximo cursor ou próxima página, e distinguir município conhecido sem linhas (`200` com coleção vazia), município desconhecido (`404`) e falhas de autenticação ou autorização.
4. **Chave de consulta GTFS.** Informar qual código o catálogo fornece para `GET /api/v1/admin/gtfs/routes/{code}` e em que escopo ele é inequívoco. Se houver colisões entre municípios ou provedores, definir uma forma de o Laravel resolver o contexto antes de habilitar a consulta para esses grupos.

### Seletor provisório de linhas

O seletor do GTFS Studio usa o catálogo geral `GET /api/lines?page=…&per_page=100` com Sanctum. Carrega as páginas em sequência pelo par `current_page` e `last_page` e acumula registros por ID interno. O total do paginador permite sinalizar divergências na contagem dos registros recebidos. A quantidade exibida conta os grupos públicos já carregados. Somente o clique em **Consultar GTFS** chama `/api/v1/admin/gtfs/routes/{code}`.

Os registros são agrupados por código e por fonte quando identificável. No contrato atual, o modelo omite `provider`. Um `sptrans_id` presente identifica a SPTrans pela restrição do esquema canônico. O frontend usa uma origem e um destino de um registro do grupo para exibição e permite buscar localmente em todos os terminais do grupo. Como o catálogo ainda ordena apenas por código na origem, alterações simultâneas no cadastro durante a paginação podem deslocar registros entre páginas. A paginação municipal futura deve ser incorporada ao serviço de catálogo quando o filtro tiver contrato Laravel.

O catálogo geral ainda não devolve os campos semânticos do Studio. Os rótulos de `GET /api/lines` no seletor são os do cadastro de compatibilidade. O Angular não interpreta TP/TS ou SL e não faz consultas GTFS por opção para preencher o seletor. Para exibir orientação oficial também nessa lista, o contrato de catálogo precisa expor os campos do resolvedor.

Uma linha operacional pode estar no seletor sem rota ou pattern GTFS. O Studio informa essa situação separadamente. Se a API GTFS retornar registros operacionais, mas nenhum corresponder aos IDs do grupo selecionado, o Studio informa a divergência de cadastro.

## Rotas do GTFS Studio

Prefixo Laravel `/api/v1/admin/gtfs`. Respostas de sucesso em JSON usam o envelope `{"data": ...}`. As rotas abaixo não declaram parâmetros de query.

| Método e caminho | Entrada | Resposta observada |
| --- | --- | --- |
| GET `/routes/{code}` | Código público com regex `[A-Za-z0-9][A-Za-z0-9.-]{0,31}`. | 200 com `code`, `lines`, `routes`, `patterns`, `mappings`, `derivations`. Os padrões incluem viagens, paradas e geometria GeoJSON quando válida. |
| POST `/normalizations/preview` | Plano como corpo JSON. Limite Laravel de 20 requisições/minuto. | 200 com `plan`, `status` (`requires_anchor_selection` ou `validated`), `alerts`, e conforme o resultado `anchor_alternatives`, `segments` e `plan_hash`. Segmentos validados incluem linha, geometria, extensão, paradas e âncoras. |
| POST `/normalizations` | `{"plan": {...}, "plan_hash": "..."}`; hash da prévia validada, com 64 caracteres hexadecimais minúsculos. Limite Laravel de 5 requisições/minuto. | 202 com `id` e possivelmente `state` para execução aceita/em andamento. 200 com `id` e `state` quando reaproveita resultado concluído. |
| GET `/normalizations` | Sem corpo ou filtros. | 200 com os últimos 50 jobs por ID decrescente, com `id`, `actor`, `state`, `plan_hash`, `feed_version_id`, `error_code`, `created_at`, `finished_at`. |
| GET `/normalizations/{id}` | ID numérico positivo. | 200 com o registro completo, incluindo adicionalmente `plan`, `patterns`, `attempts` e `started_at`. |

O catálogo associa linhas operacionais ao código público. A API não fornece uma lista de linhas elegíveis por pattern. A interface lista as linhas operacionais da resposta e indica mappings que coincidem com o feed, a rota e o pattern selecionados. Os mappings da linha aparecem em tabela própria. As derivações da seleção usam `source_feed_version_id` e `parent_pattern_id`. O LineString retorna pares longitude/latitude e a sequência de cada ocorrência é `stops[].sequence`. IDs de shape, geometria e coordenadas de parada podem ser nulos.

O plano exige `code`, `source_feed_version_id` e `parent_pattern_id` (IDs inteiros positivos) e `segments` (lista de 2 a 8 elementos). Cada elemento exige `operational_line_id` positivo, `source_start_sequence` inteiro ≥ 0 e `source_end_sequence` inteiro ≥ 1. `geometry_start_anchor` e `geometry_end_anchor` são opcionais e inteiros ≥ 0. `evidence_reference` é opcional, texto de até 500 caracteres. O Go verifica ordem dos segmentos, seleção do padrão e compatibilidade com o feed e as geometrias de origem.

## Regras e resultados da prévia

- O pattern precisa pertencer a um feed SPTrans ativo e pronto, com shape válido e viagem associada. O plano usa as sequências reais de `stops[].sequence`, inclusive quando um mesmo GTFS Stop ID aparece mais de uma vez.
- Os segmentos cobrem a lista ordenada inteira, compartilham a ocorrência de divisão e têm limites crescentes. O Go rejeita saltos do fim ao início de um percurso circular. Os limites são posições no percurso GTFS; a identidade de sentido vem da linha operacional selecionada.
- Cada segmento exige uma linha operacional SPTrans distinta do mesmo código, com CL definido e SL igual a 1 ou 2. O Go usa os dados operacionais dessa linha e informa as ocorrências inicial e final do segmento separadamente.
- Sem indicação explícita, a primeira e a última âncora são os vértices externos do shape. Âncoras internas podem ser omitidas para cálculo no processor. Quando indicadas nos dois segmentos vizinhos, devem ser iguais e corresponder à sequência real de um vértice do shape. O índice do array GeoJSON não é essa sequência.
- Em caso de ambiguidade, `requires_anchor_selection` devolve `anchor_alternatives` por sequência da ocorrência de divisão, com `anchor`, `score_m` e posição do vértice. `validated` devolve o plano com âncoras resolvidas, hash, segmentos com geometria/extremos e alertas. Uma prévia não cria job e não confirma publicação ou verificação de todos os horários associados.
- A persistência é outro contrato. `jobs.go` revalida a prévia e, na etapa de gravação, reaplica regras a partir do feed original. O editor envia somente o `plan` devolvido pela prévia validada e o `plan_hash` após confirmação. O ator continua sendo definido pelo Laravel. O POST pode devolver 202 com apenas o ID e 200 quando o backend reaproveita um resultado concluído. O GET de detalhe informa o estado efetivo; `patterns` pode ser nulo e, quando disponível, traz IDs, código derivado, linha operacional e contagem de paradas. O job importa um snapshot experimental a partir do feed original, sem publicar o feed.

O Studio atualiza o catálogo após `succeeded` e mantém as referências retornadas pelo job durante a visita, mesmo se houver atraso ou falha na leitura do catálogo. Divergências com regras derivadas já persistidas ou disputas pela mesma linha operacional podem causar `normalization_failed` no job, mesmo após uma prévia válida.

## Consulta de geometria derivada

`GET /api/v1/gtfs/preview/feeds/{feedId}/lines/{lineId}/derived-patterns/{code}` exige Sanctum, ambiente `local` ou `testing` e `GTFS_PREVIEW_ENABLED=true`. Caso disponível, devolve `data.preview_only`, `operational_line_id` e o pattern correspondente com geometria, ocorrências ordenadas por `pattern_sequence` e extremos GTFS. A identidade CL/SL e os terminais operacionais vêm do catálogo. Um 404 pode indicar prévia desabilitada ou referência indisponível na view do Laravel. O Studio preserva os dados do job nessa situação. Detalhes de viagens não integram essa resposta.

## Semântica operacional

As linhas de `GET /api/v1/admin/gtfs/routes/{code}` e de `POST /api/v1/admin/gtfs/normalizations/preview` (em `data.segments[].line`) têm o mesmo contrato. `id` é inteiro e `code` é texto. `cl` e `sl` são inteiros anuláveis. `is_circular` é booleano anulável. `tp`, `ts`, `expected_origin`, `expected_destination` e `oriented_description` são textos anuláveis. `origin` e `destination` são aliases de compatibilidade para os extremos esperados. A apresentação usa a descrição e os extremos resolvidos no Go.

`semantic_provenance` identifica a regra do backend. `semantic_status` aceita `expected`, `missing_labels`, `coincident_labels` e `unknown_direction`. O estado esperado descreve a orientação textual, sem indicar confirmação de mapping ou validação de GPS.

No catálogo, `patterns[].gtfs_headsign` é o destino anunciado e pode ser nulo. `first_stop` e `last_stop` são ocorrências ou `null`. Uma ocorrência contém `sequence`, `gtfs_stop_id`, `name`, `lat` e `lng`; nome e coordenadas podem ser nulos. Para originais, a interface só apresenta extremos SPTrans associados se houver exatamente uma linha com mapping confirmado e vigente para aquele feed, rota, pattern e direção GTFS. Derivados usam a identificação explícita da linha no catálogo ou no job. Os extremos GTFS são exibidos separadamente em ambos os casos. O detalhe do job inclui IDs e contagens, sem um snapshot da semântica operacional. O plano e o hash de normalização continuam com o mesmo contrato.

## Correções semânticas

O contrato de gravação não aceita sobrescritas de origem, destino, headsign ou sentido, nem opera sem segmentação. O preview deriva os extremos das ocorrências e lê o sentido da linha operacional. Na exportação derivada, o normalizador limpa o headsign e reaproveita os demais dados da viagem, inclusive o sentido original. Uma fase futura precisa de um contrato backend para revisão semântica independente de recorte, com identificação do feed e do pattern, validação dos campos, trilha de revisão e preservação do original.

## Conferência de associação direta

O Studio usa `POST /api/v1/admin/gtfs/line-route-mappings` com Sanctum e autorização administrativa, limitado a 20 requisições por minuto no Laravel. A requisição exige `operational_line_id`, `feed_version_id`, `route_id`, `pattern_id`, `confirm` e `reason` (até 500 caracteres). `gtfs_direction_id` aceita 0, 1 ou nulo. `replace_mapping_id` aceita ID positivo ou nulo. O ator é atribuído no Laravel.

O processor valida identidades, compatibilidade e geometria. `confirm: false` registra pendência em feed pronto. `confirm: true` exige feed publicado como ativo. HTTP 201 indica criação e HTTP 200 pode indicar reutilização ou atualização de mapping. O resultado inclui identificadores, estado, vigência, ator, justificativa, eventual vínculo substituído, semântica da linha, metadados do pattern e `operationally_available`. A disponibilidade ao passageiro segue esse booleano.

Em `409`, `error` pode vir com `existing_mapping_ids`. O painel detalha os IDs com dados do catálogo. O Go só permite substituir um único mapping conflitante. O operador precisa selecioná-lo e autorizar explicitamente a substituição antes de reenviar com `confirm: true`. Conflitos múltiplos e vínculos inelegíveis exigem revisão. O catálogo é relido após sucesso, preservando a seleção e a instância do mapa.

A ativação real depende da migration `2026_10_25_000013_gtfs_studio_mapping_events`, dos serviços Laravel e Go atualizados e da configuração de autorização do Studio. GPS é evidência de conferência e pode estar ausente.

### GPS disponível hoje

`GET /api/lines/{lineId}/buses` usa Sanctum. O Laravel resolve o ID operacional no cadastro e chama o processor com o `sptrans_id` (CL) correspondente. A resposta do `BusDTO` contém `prefix`, `accessible`, `latitude` e `longitude`, sem eco de CL e sem horário GPS. O Studio preserva as coordenadas no mapa e consulta apenas a linha selecionada, no máximo a cada 10 segundos como no PWA, com uma requisição por vez. A camada é removida na troca, no fechamento ou ao desativá-la.

O processor grava a observação com horário no Valkey. O endpoint de progresso expõe `observed_at` e identidade do snapshot, mas não as coordenadas brutas da mesma amostra. A correspondência por prefixo entre duas respostas não identificaria com segurança a mesma amostra. Como o Laravel também pode converter falha na fonte em lista vazia, o Studio informa quando a API não retorna posições e reserva a mensagem de falha para erros HTTP ou de contrato que sejam observáveis.

## Acesso e dependências

- Enviar `Accept: application/json` e token de usuário via `Authorization: Bearer …` para `auth:sanctum`. A autenticação existente usa `POST /api/auth/login` com e-mail e senha e devolve `data.user` e `data.token`. `POST /api/auth/logout` exige Sanctum.
- O Laravel exige `GTFS_STUDIO_ENABLED=true`, ambiente `local` ou `testing` e ID do usuário em `GTFS_STUDIO_ADMIN_IDS`. O próprio Laravel determina o `actor` e encaminha ao processor com credencial interna de pelo menos 32 caracteres. O Angular usa exclusivamente a URL Laravel.
- O Compose usa as opções administrativas do ambiente local e monta `GTFS_STUDIO_SOURCE_DIR` somente para leitura. O processor depende de PostgreSQL/PostGIS, tabelas de jobs e derivação e publicação SPTrans ativa. A submissão exige o diretório original normalizado.
- O catálogo cobre SPTrans. O processor limita requisições concorrentes do Studio a quatro, aceita um job de normalização ativo e usa estados `running`, `succeeded` e `failed`. A prévia não altera o feed. Os resultados de normalização permanecem experimentais e sujeitos à confirmação GPS. Respostas encaminhadas usam `Cache-Control: no-store`.

## Erros observados

| Status | Origem e significado |
| --- | --- |
| 400 | Go rejeita JSON inválido, campos inesperados ou corpo acima de 32 KiB (`invalid_request`). |
| 401 | Requisição sem autenticação válida no Sanctum ou credencial interna recusada pelo processor. |
| 403 | Usuário autenticado fora da lista administrativa. |
| 404 | Studio desabilitado/ambiente incompatível, rota inválida ou seleção ausente (`gtfs_selection_not_found`). |
| 409 | Prévia perdeu validade (`gtfs_plan_changed`) ou já há normalização em curso (`gtfs_normalization_in_progress`). |
| 422 | Validação Laravel (`message` e `errors`) ou validação Go (`invalid_segmentation_plan`). |
| 429 | Limite Laravel ou capacidade do processor (`studio_busy`). |
| 503 | Credencial interna ausente ou inadequada, processor indisponível (`gtfs_studio_unavailable`) ou diretório obrigatório ausente (`gtfs_source_directory_required`). |

`POST /api/admin/sync/valkey` também aparece no arquivo de rotas, fora do grupo Sanctum. O Admin não consome essa rota. Os testes Laravel fornecidos cobrem autenticação, ambiente, lista administrativa e encaminhamento de submissão com actor do servidor. A fase 01 não executou os testes Laravel.
