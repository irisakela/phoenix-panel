-- Dashboard layouts: how each user arranges their server list (folders,
-- pinned servers and a custom order), so the layout follows them between
-- browsers and devices. The layout is a small JSON document that only the
-- panel's frontend reads.
CREATE TABLE IF NOT EXISTS `phoenix_dashboard_layouts` (
  `user_id` int(10) unsigned NOT NULL,
  `layout` mediumtext NOT NULL,
  `updated_at` timestamp NULL DEFAULT NULL,
  PRIMARY KEY (`user_id`),
  CONSTRAINT `phoenix_dashboard_layouts_user_id_foreign` FOREIGN KEY (`user_id`) REFERENCES `users` (`id`) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;
