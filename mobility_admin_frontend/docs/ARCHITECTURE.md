# Arquitetura

O proxy local usa a API Laravel Go em `http://127.0.0.1:8000`, publicada pelo módulo Compose `backend-go`. Para configurar o proxy do Angular e a conta administrativa, consulte o [README do Admin](../README.md). Os registros abaixo descrevem os contratos e verificações de suas respectivas etapas.

O OpenTransit Admin é uma SPA Angular 21 independente. O bootstrap standalone registra o Router e o HttpClient. O TypeScript e os templates usam checagem strict. O Angular Build produz os arquivos estáticos e integra o Vitest. O Tailwind 4 é processado pelo PostCSS.

| Diretório | Responsabilidade |
| --- | --- |
| `src/app/layout/` | Layout, navegação lateral recolhível, cabeçalho e ícones. |
| `src/app/core/` | Configuração Laravel e estado de tema. |
| `src/app/core/auth/` | Sessão, cliente de autenticação, guards e interceptação do HTTP administrativo. |
| `src/app/features/login/` | Formulário de acesso administrativo e mensagens de validação. |
| `src/app/features/dashboard/` | Visão operacional demonstrativa e dados da demonstração. |
| `src/app/features/gtfs-studio/` | Estrutura visual e cliente Angular HttpClient/Zod. |
| `src/app/features/unavailable/` | Página comum para módulos pendentes e rotas desconhecidas. |

O layout é carregado no bootstrap. Cada funcionalidade interna é carregada por rota lazy. O tema usa variáveis CSS, com escuro como padrão, e persiste a preferência visual no navegador. A interface tem navegação por teclado, estados com texto e tabela com rolagem horizontal em telas estreitas.

O protótipo disponível é a Home Compacta V3, uma experiência mobile de passageiros com Início, Mapa, Favoritos e Perfil. Foram adaptados Manrope e Sora, fundo e superfícies, acentos de status, cantos de cards e hierarquia visual. O layout desktop e o menu administrativo foram definidos a partir das prioridades desta fase. O runtime React, o mecanismo de ações e as coleções do Meta AI ficam restritos ao material de referência.

O login usa `POST /api/auth/login` e confirma o acesso no histórico do GTFS Studio antes de ativar a sessão. O guard protege a área administrativa e aguarda a revalidação do token salvo quando a aba é recarregada. A sessão guarda o token Sanctum e, quando retornados pelo login, o nome e o e-mail em `sessionStorage`. O interceptor limita o envio do Bearer ao caminho administrativo configurado. Um 401 ou 403 numa operação autenticada limpa a sessão e volta ao login. O logout explícito chama o Laravel, que revoga todos os tokens da conta.

O cliente HTTP GTFS Studio usa a sessão e tem base relativa `/api`. A tela consome o catálogo real e mantém a seleção do pattern (feed e ID) e da ocorrência (posição na lista retornada). Leaflet interpreta o LineString e sobrepõe as paradas à camada raster OpenStreetMap. A mudança de estilo aplica um filtro só aos tiles e preserva as camadas de dados e a câmera. Em áreas onde os tiles falham, o fundo quadriculado permanece visível. As imagens são carregadas pelo navegador sob demanda, com atribuição no mapa e cache HTTP padrão. [Política de tiles OpenStreetMap](https://operations.osmfoundation.org/policies/tiles/). Ocorrências colocalizadas podem ser percorridas com cliques consecutivos no marcador. Paradas sem coordenadas permanecem visíveis na lista. O editor usa limites de ocorrência e âncoras sugeridas pelo Go. O Angular só desenha os recortes retornados pelo endpoint de prévia. O fluxo de persistência usa o plano resolvido da prévia após confirmação, acompanha um job por vez com polling sequencial e combina as referências do resultado com o catálogo. Escopo e estado dos jobs ficam na tela do GTFS Studio. O seletor consulta o endpoint de prévia derivada para obter o shape e as paradas. O dashboard importa apenas seu conjunto demonstrativo. A aplicação opera sem Service Worker.
