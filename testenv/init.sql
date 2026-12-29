-- Seed WordPress-style UTF-8 / emoji / binary data for Netivo DB Backup integration tests.
SET NAMES utf8mb4;

CREATE DATABASE IF NOT EXISTS `wp_test`
  CHARACTER SET utf8mb4
  COLLATE utf8mb4_unicode_ci;

USE `wp_test`;

-- Ensure wp_user exists with nasty special-character password (s3cr3t!'"$&;) and dump privileges.
CREATE USER IF NOT EXISTS 'wp_user'@'%' IDENTIFIED BY 's3cr3t!\'"$&;';
GRANT SELECT, SHOW VIEW, TRIGGER, LOCK TABLES ON `wp_test`.* TO 'wp_user'@'%';
FLUSH PRIVILEGES;

CREATE TABLE IF NOT EXISTS `wp_posts` (
  `id` BIGINT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY,
  `post_title` VARCHAR(255) NOT NULL,
  `post_content` LONGTEXT NOT NULL,
  `meta_serialized` TEXT NOT NULL,
  `created_at` TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

CREATE TABLE IF NOT EXISTS `wp_posts_audit` (
  `audit_id` BIGINT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY,
  `post_id` BIGINT UNSIGNED NOT NULL,
  `action` VARCHAR(32) NOT NULL,
  `logged_at` TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

CREATE TABLE IF NOT EXISTS `wp_blobs` (
  `id` INT NOT NULL PRIMARY KEY,
  `label` VARCHAR(64) NOT NULL,
  `payload` VARBINARY(256) NOT NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

DELIMITER //
CREATE TRIGGER `trg_wp_posts_audit`
AFTER INSERT ON `wp_posts`
FOR EACH ROW
BEGIN
  INSERT INTO `wp_posts_audit` (`post_id`, `action`) VALUES (NEW.`id`, 'insert');
END//
DELIMITER ;

INSERT INTO `wp_posts` (`post_title`, `post_content`, `meta_serialized`) VALUES
  (
    'Zażółć gęślą jaźń — ĄĆĘŁŃÓŚŹŻ',
    'Polish diacritics check: zażółć gęślą jaźń & emojis: 🚀🔥✅💾🐘\nLine 2 with ''single quotes'', "double quotes", and \\backslash\\.',
    'a:2:{s:4:"site";s:14:"Netivo Test 🚀";s:6:"polish";s:6:"Łódź";}'
  ),
  (
    'WordPress Backup Check #2',
    'Special shell chars: $HOME `whoami` ; rm -rf / && || !',
    'a:1:{s:5:"emoji";s:4:"💾";}'
  );

INSERT INTO `wp_blobs` (`id`, `label`, `payload`) VALUES
  (1, 'binary-check', UNHEX('000102030A0D1A27225C7F80FFDEADBEEF'));

CREATE ALGORITHM=UNDEFINED DEFINER='wp_user'@'%' SQL SECURITY DEFINER
VIEW `v_wp_posts_summary` AS
SELECT `id`, `post_title` FROM `wp_posts`;
