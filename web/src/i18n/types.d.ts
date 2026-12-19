// Gives t() type-checked keys and autocompletion based on the English files.
import 'i18next'
import type account from '../locales/en/account.json'
import type admin from '../locales/en/admin.json'
import type auth from '../locales/en/auth.json'
import type common from '../locales/en/common.json'
import type dashboard from '../locales/en/dashboard.json'
import type domains from '../locales/en/domains.json'
import type drive from '../locales/en/drive.json'
import type infra from '../locales/en/infra.json'
import type monitoring from '../locales/en/monitoring.json'
import type server from '../locales/en/server.json'

declare module 'i18next' {
  interface CustomTypeOptions {
    defaultNS: 'common'
    resources: {
      common: typeof common
      auth: typeof auth
      dashboard: typeof dashboard
      server: typeof server
      account: typeof account
      admin: typeof admin
      monitoring: typeof monitoring
      domains: typeof domains
      drive: typeof drive
      infra: typeof infra
    }
  }
}
