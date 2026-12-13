-- Passkeys (WebAuthn) for signing in without a password.
-- New phoenix_* table only; no Pterodactyl table changes.
CREATE TABLE IF NOT EXISTS `phoenix_passkeys` (
  `id` int(10) unsigned NOT NULL AUTO_INCREMENT,
  `user_id` int(10) unsigned NOT NULL,
  -- base64url of the credential id, to find the passkey at sign-in.
  `credential_id` varchar(191) NOT NULL,
  -- The webauthn.Credential record (public key, sign count, flags) as JSON.
  `credential` text NOT NULL,
  `name` varchar(191) NOT NULL,
  `created_at` timestamp NULL DEFAULT NULL,
  `last_used_at` timestamp NULL DEFAULT NULL,
  PRIMARY KEY (`id`),
  UNIQUE KEY `phoenix_passkeys_credential_id_unique` (`credential_id`),
  KEY `phoenix_passkeys_user_id_foreign` (`user_id`),
  CONSTRAINT `phoenix_passkeys_user_id_foreign` FOREIGN KEY (`user_id`) REFERENCES `users` (`id`) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;
