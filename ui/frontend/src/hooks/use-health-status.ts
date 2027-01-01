import { useQuery } from '@tanstack/react-query';

export interface HealthStatus {
  status: string;
  igdb_status: 'ok' | 'not_configured' | 'invalid_credentials';
  backup_available: boolean;
}

export function useHealthStatus(monitor = false) {
  return useQuery<HealthStatus>({
    queryKey: ['health'],
    queryFn: async () => {
      const r = await fetch('/health', { cache: 'no-store', signal: AbortSignal.timeout(6000) });
      if (!r.ok) throw new Error('Health check failed');
      const health: HealthStatus = await r.json();
      if (health.status !== 'ok') throw new Error('Server unavailable');
      return health;
    },
    retry: false,
    networkMode: 'always',
    refetchInterval: monitor ? (query) => (query.state.status === 'error' ? 5000 : 30000) : false,
    staleTime: 60_000,
    refetchOnWindowFocus: true,
  });
}
