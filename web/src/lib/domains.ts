// Types and helpers of the domain manager (Phoenix).

export interface DnsRecord {
  id: string
  type: string
  name: string
  content: string
  ttl: number
  proxied: boolean
  priority: number | null
  weight?: number
  port?: number
}

export interface ServerDomain {
  id: number
  name: string
  subdomain: string
  zone_id: number
  zone: string
  manual: boolean
  kind: 'game' | 'website'
  https: boolean
  allocation_id: number | null
  address: string
  port: number
  record_type: string | null
  target: string | null
  srv_service: string | null
  status: 'active' | 'pending' | 'waiting' | 'error'
  last_error: string | null
  synced_at: string | null
  server_id: number
  server_name?: string | null
  server_identifier?: string | null
  records: DnsRecord[]
}

export interface DnsZone {
  id: number
  domain: string
  provider: 'manual' | 'cloudflare'
  owner_id: number | null
  owner_name?: string | null
  allow_servers: boolean
  verified: boolean
  verify_record: DnsRecord | null
  domains_count: number
}

export interface DomainSettings {
  enabled: boolean
  user_domains: boolean
  https_available: boolean
  max_per_server: number
  max_per_user: number
  panel_target: string
  panel_address: string
}

export const statusTone = { active: 'green', pending: 'amber', waiting: 'amber', error: 'red' } as const

/** What players or visitors type: the host alone when an SRV record or a website carries the port. */
export function joinAddress(d: ServerDomain): string {
  if (d.kind === 'website') return d.address || d.name
  if (d.srv_service || !d.port) return d.name
  return `${d.name}:${d.port}`
}

/** A record's name relative to its domain, the way most DNS providers ask for it ("@", "play"). */
export function relativeName(name: string, domain: string): string {
  if (name === domain) return '@'
  return name.endsWith(`.${domain}`) ? name.slice(0, -domain.length - 1) : name
}
