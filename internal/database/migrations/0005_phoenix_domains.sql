-- Domain manager: users connect their own domains and link them to their
-- servers, as a game address or as a website the panel serves over HTTPS.
-- New phoenix_* tables only; no Pterodactyl table changes.

-- A domain connected to the panel. user_id is the user who owns it; NULL
-- is a panel domain an administrator offers for server subdomains.
-- provider is "cloudflare" (records are managed through an API token,
-- stored encrypted with the APP_KEY) or "manual" (the owner adds the
-- records at their DNS provider and Phoenix checks them). Manual domains
-- are verified with a TXT record holding verify_token.
CREATE TABLE IF NOT EXISTS `phoenix_dns_zones` (
  `id` int(10) unsigned NOT NULL AUTO_INCREMENT,
  `user_id` int(10) unsigned DEFAULT NULL,
  `domain` varchar(191) NOT NULL,
  `provider` varchar(32) NOT NULL,
  `provider_zone_id` varchar(191) DEFAULT NULL,
  `credential` text DEFAULT NULL,
  `allow_servers` tinyint(1) NOT NULL DEFAULT 1,
  `verify_token` varchar(64) NOT NULL,
  `verified_at` timestamp NULL DEFAULT NULL,
  `created_at` timestamp NULL DEFAULT NULL,
  `updated_at` timestamp NULL DEFAULT NULL,
  PRIMARY KEY (`id`),
  UNIQUE KEY `phoenix_dns_zones_domain_unique` (`domain`),
  KEY `phoenix_dns_zones_user_id_index` (`user_id`),
  CONSTRAINT `phoenix_dns_zones_user_id_foreign` FOREIGN KEY (`user_id`) REFERENCES `users` (`id`) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

-- A host name (a zone's apex when subdomain is empty) linked to a server.
-- kind "game" points at the server's allocation, with an optional SRV
-- record; kind "website" points at the panel, which passes the requests to
-- the allocation (over HTTPS with a Let's Encrypt certificate when https
-- is set). There is no foreign key on server_id: when a server is deleted
-- the domain manager still needs the row to remove its records.
-- allocation_id NULL follows the server's primary allocation.
CREATE TABLE IF NOT EXISTS `phoenix_server_domains` (
  `id` int(10) unsigned NOT NULL AUTO_INCREMENT,
  `server_id` int(10) unsigned NOT NULL,
  `zone_id` int(10) unsigned NOT NULL,
  `subdomain` varchar(191) NOT NULL DEFAULT '',
  `kind` varchar(16) NOT NULL DEFAULT 'game',
  `https` tinyint(1) NOT NULL DEFAULT 0,
  `allocation_id` int(10) unsigned DEFAULT NULL,
  `srv_service` varchar(32) DEFAULT NULL,
  `state` varchar(16) NOT NULL DEFAULT 'pending',
  `record_type` varchar(8) DEFAULT NULL,
  `record_id` varchar(191) DEFAULT NULL,
  `record_target` varchar(191) DEFAULT NULL,
  `srv_record_id` varchar(191) DEFAULT NULL,
  `srv_port` int(10) unsigned DEFAULT NULL,
  `last_error` varchar(191) DEFAULT NULL,
  `synced_at` timestamp NULL DEFAULT NULL,
  `created_at` timestamp NULL DEFAULT NULL,
  `updated_at` timestamp NULL DEFAULT NULL,
  PRIMARY KEY (`id`),
  UNIQUE KEY `phoenix_server_domains_zone_subdomain_unique` (`zone_id`, `subdomain`),
  KEY `phoenix_server_domains_server_id_index` (`server_id`),
  CONSTRAINT `phoenix_server_domains_zone_id_foreign` FOREIGN KEY (`zone_id`) REFERENCES `phoenix_dns_zones` (`id`) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;
