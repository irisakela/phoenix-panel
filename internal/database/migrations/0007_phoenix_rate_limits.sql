-- Rate limits and login attempt counters, so they survive restarts and are
-- shared by every Phoenix instance on the same database.
-- New phoenix_* table only; no Pterodactyl table changes.
CREATE TABLE IF NOT EXISTS `phoenix_rate_limits` (
  `key` varchar(191) NOT NULL,
  `hits` int(10) unsigned NOT NULL DEFAULT 0,
  `reset_at` datetime(6) NOT NULL,
  PRIMARY KEY (`key`),
  KEY `phoenix_rate_limits_reset_at_index` (`reset_at`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;
