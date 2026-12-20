-- Per-user privacy preferences ("Hide sensitive info", for streaming or
-- screen sharing). New phoenix_* table only; no Pterodactyl table changes.
CREATE TABLE IF NOT EXISTS `phoenix_user_privacy` (
  `user_id` int(10) unsigned NOT NULL,
  `hide_sensitive` tinyint(1) NOT NULL DEFAULT 0,
  `updated_at` timestamp NULL DEFAULT NULL,
  PRIMARY KEY (`user_id`),
  CONSTRAINT `phoenix_user_privacy_user_id_foreign` FOREIGN KEY (`user_id`) REFERENCES `users` (`id`) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;
