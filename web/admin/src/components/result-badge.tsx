import { Badge } from '@/components/ui/badge'

export function ResultBadge({ result }: { result: string }) {
  const variant =
    result === 'success' ? 'ok' : result === 'denied' ? 'danger' : result === 'failure' ? 'warn' : 'neutral'
  return <Badge variant={variant}>{result}</Badge>
}
