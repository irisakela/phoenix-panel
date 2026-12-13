-- Modrinth installs: one row per mod, plugin or modpack a user installed
-- from the mod browser, so the panel can show the progress of a running
-- install and a short history.
CREATE TABLE IF NOT EXISTS `phoenix_mod_installs` (
  `id` bigint(20) unsigned NOT NULL AUTO_INCREMENT,
  `server_id` int(10) unsigned NOT NULL,
  `user_id` int(10) unsigned DEFAULT NULL,
  `kind` varchar(16) NOT NULL,
  `project_id` varchar(64) NOT NULL,
  `project_title` varchar(191) NOT NULL DEFAULT '',
  `version_id` varchar(64) NOT NULL,
  `version_name` varchar(191) NOT NULL DEFAULT '',
  `files_total` int(10) unsigned NOT NULL DEFAULT 0,
  `files_done` int(10) unsigned NOT NULL DEFAULT 0,
  `skipped` int(10) unsigned NOT NULL DEFAULT 0,
  `backup_uuid` char(36) DEFAULT NULL,
  `status` varchar(16) NOT NULL,
  `error` varchar(500) DEFAULT NULL,
  `created_at` timestamp NULL DEFAULT NULL,
  `updated_at` timestamp NULL DEFAULT NULL,
  `finished_at` timestamp NULL DEFAULT NULL,
  PRIMARY KEY (`id`),
  KEY `phoenix_mod_installs_server_id_index` (`server_id`, `id`),
  CONSTRAINT `phoenix_mod_installs_server_id_foreign` FOREIGN KEY (`server_id`) REFERENCES `servers` (`id`) ON DELETE CASCADE,
  CONSTRAINT `phoenix_mod_installs_user_id_foreign` FOREIGN KEY (`user_id`) REFERENCES `users` (`id`) ON DELETE SET NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;
