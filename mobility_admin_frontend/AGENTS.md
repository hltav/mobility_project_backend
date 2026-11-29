# OpenTransit Admin

- Mantenha as alterações dentro deste diretório e preserve os arquivos originais em `docs/prototype/`. Consulte Laravel, Go e o frontend principal em leitura quando necessário.
- Use componentes Angular standalone, TypeScript strict, templates strict, carregamento lazy e tokens de tema compartilhados. Preserve a experiência administrativa desktop-first.
- Use a API Laravel para todas as operações da aplicação. Centralize o caminho base, valide respostas na fronteira e preserve a autorização real. Mantenha `PROCESSOR_ADMIN_TOKEN` exclusivamente no servidor.
- Identifique dados demonstrativos e mantenha-os fora do cliente HTTP. Mostre módulos pendentes como indisponíveis.
- Deixe cálculos geoespaciais definitivos no backend e mantenha o build independente do frontend principal.
- Valide alterações funcionais com `npm test` e `npm run build`. Use credenciais e ambiente autorizados para verificações com a API real.
