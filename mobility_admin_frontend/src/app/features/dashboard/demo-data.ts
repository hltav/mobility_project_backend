import type { IconName } from '../../layout/icon';

export const demoMetrics: readonly {
  label: string; value: string; detail: string; icon: IconName; color: string;
}[] = [
  { label: 'Feeds GTFS', value: '8', detail: '6 publicados · 2 em revisão', icon: 'layers', color: 'blue' },
  { label: 'Linhas catalogadas', value: '1.284', detail: 'Dados de 3 fontes', icon: 'bus', color: 'green' },
  { label: 'Processamentos', value: '4', detail: '1 em execução · 3 na fila', icon: 'activity', color: 'amber' },
  { label: 'Validações pendentes', value: '12', detail: '3 com prioridade alta', icon: 'shield', color: 'red' },
];

export const demoActivity = [
  { process: 'Importação de feed', source: 'SPTrans', type: 'Importação', state: 'Concluído', color: 'green', time: 'Hoje, 10:42' },
  { process: 'Normalização de padrões', source: 'SPTrans', type: 'Normalização', state: 'Em execução', color: 'blue', time: 'Hoje, 10:21' },
  { process: 'Validação de paradas', source: 'Catálogo municipal', type: 'Validação', state: 'Em revisão', color: 'amber', time: 'Hoje, 09:56' },
  { process: 'Verificação de geometrias', source: 'Feed metropolitano', type: 'Validação', state: 'Falhou', color: 'red', time: 'Hoje, 09:18' },
];
