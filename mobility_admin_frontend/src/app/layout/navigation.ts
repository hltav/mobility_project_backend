import type { IconName } from './icon';

interface MenuItem {
  readonly path: string;
  readonly label: string;
  readonly icon: IconName;
  readonly pending?: boolean;
  readonly description?: string;
}

export const navigation: readonly { label: string; items: readonly MenuItem[] }[] = [
  {
    label: 'Visão geral',
    items: [
      { path: 'dashboard', label: 'Dashboard', icon: 'dashboard' },
      { path: 'gtfs-studio', label: 'GTFS Studio', icon: 'layers' },
    ],
  },
  {
    label: 'Engenharia de dados',
    items: [
      { path: 'catalogo', label: 'Catálogo', icon: 'database', pending: true, description: 'Consulta de linhas, paradas e versões dos dados de mobilidade.' },
      { path: 'validacao', label: 'Validação', icon: 'shield', pending: true, description: 'Revisão das verificações de qualidade dos dados de mobilidade.' },
      { path: 'processamento', label: 'Processamento', icon: 'activity', pending: true, description: 'Acompanhamento de importações e rotinas de processamento.' },
    ],
  },
  {
    label: 'Operação',
    items: [
      { path: 'monitoramento', label: 'Monitoramento', icon: 'monitor', pending: true, description: 'Acompanhamento operacional das fontes e serviços de dados.' },
      { path: 'mapa', label: 'Mapa', icon: 'map', pending: true, description: 'Exploração geográfica de linhas e paradas.' },
    ],
  },
];
