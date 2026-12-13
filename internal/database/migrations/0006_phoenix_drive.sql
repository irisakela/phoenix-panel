-- Mount as drive: app passwords for the WebDAV drive at /dav/<server>/.
-- New phoenix_* table only; no Pterodactyl table changes.

-- A password a user made to mount one server. Only a SHA-256 hash of the
-- random secret is kept; identifier finds the row. The user's access and
-- permissions are checked again on every request, so a removed subuser's
-- passwords stop working straight away.
CREATE TABLE IF NOT EXISTS `phoenix_drive_passwords` (
  `id` int(10) unsigned NOT NULL AUTO_INCREMENT,
  `user_id` int(10) unsigned NOT NULL,
  `server_id` int(10) unsigned NOT NULL,
  `identifier` char(16) NOT NULL,
  `token_hash` char(64) NOT NULL,
  `name` varchar(191) NOT NULL,
  `last_used_at` timestamp NULL DEFAULT NULL,
  `last_used_ip` varchar(45) DEFAULT NULL,
  `created_at` timestamp NULL DEFAULT NULL,
  PRIMARY KEY (`id`),
  UNIQUE KEY `phoenix_drive_passwords_identifier_unique` (`identifier`),
  KEY `phoenix_drive_passwords_user_server_index` (`user_id`, `server_id`),
  KEY `phoenix_drive_passwords_server_id_foreign` (`server_id`),
  CONSTRAINT `phoenix_drive_passwords_user_id_foreign` FOREIGN KEY (`user_id`) REFERENCES `users` (`id`) ON DELETE CASCADE,
  CONSTRAINT `phoenix_drive_passwords_server_id_foreign` FOREIGN KEY (`server_id`) REFERENCES `servers` (`id`) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;
