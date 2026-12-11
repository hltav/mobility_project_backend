# OpenTransit Admin

Aplicação administrativa desktop-first para engenharia e operação de dados de mobilidade. Inclui autenticação administrativa pelo Laravel Go, Dashboard demonstrativo e a estrutura inicial do GTFS Studio.

## Execução local

Use Node.js 22.22.0 e npm 10.9.4.

```sh
nvm use
npm ci
npm start
```

O Angular serve em [localhost:4201](http://localhost:4201). O proxy encaminha `/api/**` ao Laravel Go em `http://127.0.0.1:8000`. Defina `OPENTRANSIT_LARAVEL_ORIGIN` ao iniciar o Angular se precisar apontar para outra instância. Na raiz do repositório, `docker compose up -d --build` carrega o módulo `docker/compose.backend-go.yml`. Veja o [guia do backend Go](../BACKEND_GO.md).

```sh
npm test
npm run build
```

O build estático fica em `dist/opentransit-admin/browser/`. Na hospedagem, configure o fallback do Angular para rotas da aplicação e encaminhe `/api/*` ao Laravel no mesmo domínio.

## Acesso administrativo

Abra [localhost:4201/login](http://localhost:4201/login) e use uma conta Laravel existente cujo ID esteja em `BACKEND_GO_GTFS_STUDIO_ADMIN_IDS`. Configure `BACKEND_GO_GTFS_STUDIO_ENABLED` no Compose. O GTFS Studio deve estar habilitado em um ambiente `local` ou `testing`. Após a confirmação pelo Laravel, a aplicação abre o Dashboard. O botão **Sair** solicita ao Laravel a revogação dos tokens da conta.

- Dashboard com indicadores e tabela de atividade demonstrativos.
- GTFS Studio com catálogo autenticado de linhas, seleção de pattern e visualização de geometria e paradas. Inclui editor, prévia, salvamento de normalização e acompanhamento do job.
- Catálogo, Validação, Processamento, Monitoramento e Mapa identificados como indisponíveis.

## Validação manual do GTFS Studio

1. Com Angular e Laravel em execução, entre em [localhost:4201/gtfs-studio](http://localhost:4201/gtfs-studio) com sua conta autorizada.
2. Abra **Linha de transporte**, selecione `1014-10` e clique em **Consultar GTFS**. Selecione o pattern 3 do feed 1. Confira as 80 ocorrências, o traçado e as linhas 13 (CL 2609, SL 1) e 14 (CL 35377, SL 2).
3. Selecione uma ocorrência no mapa e outra na lista. Amplie para ver a numeração. Alterne entre Automático, Claro e Escuro e confira se o zoom, o enquadramento e a seleção permanecem. Bloqueie apenas o domínio de tiles nas ferramentas do navegador para conferir o fundo local.
4. Compare Mappings existentes e Patterns derivados nas tabelas. Abra Viagens do pattern para conferir IDs.
5. Abra **Criar patterns derivados**. Use **Fim** do primeiro segmento e selecione a ocorrência de sequência 41. Confira se o início do segundo segmento acompanha a divisão. Associe as linhas operacionais 13 e 14.
6. Use **Gerar prévia**. Se houver alternativas de âncora, selecione as opções retornadas pelo backend e solicite nova prévia. Confira as cores e os extremos resultantes. A ação é somente de simulação.
7. Teste adicionar e remover segmentos, redefinir, cancelar e trocar de pattern. Em um percurso circular, compare ocorrências com o mesmo GTFS Stop ID e sequências diferentes.

## Teste manual de persistência

1. Acesse o GTFS Studio com a conta administrativa e selecione `1012-10` em **Linha de transporte** e clique em **Consultar GTFS**. Selecione o original 1 do feed 1 e confira as 41 ocorrências.
2. Monte uma divisão com as linhas disponíveis, gere a prévia e resolva essas âncoras quando solicitadas. Confira o plano validado antes de salvar.
3. Clique em **Salvar normalização** e **Confirmar salvamento** apenas no ambiente autorizado para criar o feed derivado experimental. Acompanhe o ID do job até **Concluído** ou **Falhou**.
4. Após sucesso, confira o feed e os patterns retornados pelo job. Selecione um derivado e confira o mapa, as ocorrências e a identificação operacional. Se o catálogo ainda não listar o novo derivado, o Studio mantém a referência do job enquanto a tela estiver aberta.
5. Compare as descrições esperadas das linhas 10 e 9 com o resolvedor. A edição semântica exige um contrato de gravação próprio.

## Validação manual da semântica

- Em `1014-10`, confira **CPTM PERUS — MORRO DOCE** na linha 13 e **MORRO DOCE — CPTM PERUS** na linha 14.
- Em `1012-10`, confira **TERM. JD. BRITANIA — JD. MONTE BELO** na linha 10 e **JD. MONTE BELO — TERM. JD. BRITANIA** na linha 9.
- Compare as descrições na tabela e no seletor do editor. Gere uma prévia e confira a descrição de cada segmento ao lado dos extremos esperados SPTrans e das ocorrências GTFS. No pattern original, verifique o headsign e as paradas separadamente, inclusive quando não houver uma linha operacional inequivocamente associada.

## Conferência de associação no Studio

- Consulte `1016-10`. No feed 1, confira o mapping 4 confirmado da linha operacional 17 no pattern 5.
- Selecione o pattern 6 e clique em **Associar pattern à linha**. Confira rota 5, shape 1916, as 37 ocorrências e o destino anunciado. Selecione a linha 18 (CL 33599, SL 2) e compare os extremos esperados às paradas GTFS.
- Use **Mostrar veículos no mapa** para conferir prefixos e posições brutas, inclusive fora do traçado. Alterne a linha, desative a camada e feche a conferência para verificar o cancelamento das consultas.
- Use **Abrir no PWA** nas linhas 17 e 18 para comparar a apresentação do passageiro. Em ambiente local, o destino padrão é `http://localhost:4200`. Para publicar o Admin, configure a meta tag `opentransit-pwa-base-url` no HTML servido com a URL pública do PWA.
- Após liberação explícita do ambiente pelo backend, informe a justificativa, escolha pendente ou confirmado conforme o feed e marque a confirmação administrativa. Salve o pattern 6 para a linha 18 e confira a atualização automática do catálogo. Em caso de conflito, revise os IDs e preserve o mapping 4 da linha 17.
- Confira a mensagem de disponibilidade operacional. Use o link no resultado para validar no PWA quando o Laravel devolver disponibilidade positiva.

Consulte a [arquitetura](docs/ARCHITECTURE.md) e os [contratos Laravel observados](docs/API-CONTRACTS.md).
