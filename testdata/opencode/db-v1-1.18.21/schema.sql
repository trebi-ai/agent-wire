CREATE TABLE `session` (
	`id` text PRIMARY KEY,
	`parent_id` text,
	`directory` text NOT NULL,
	`title` text NOT NULL,
	`version` text NOT NULL,
	`agent` text,
	`model` text,
	`time_updated` integer NOT NULL
);
CREATE TABLE `message` (
	`id` text PRIMARY KEY,
	`session_id` text NOT NULL,
	`time_created` integer NOT NULL,
	`time_updated` integer NOT NULL,
	`data` text NOT NULL
);
CREATE INDEX `message_session_time_created_id_idx` ON `message` (`session_id`,`time_created`,`id`);
CREATE TABLE `part` (
	`id` text PRIMARY KEY,
	`message_id` text NOT NULL,
	`session_id` text NOT NULL,
	`time_created` integer NOT NULL,
	`time_updated` integer NOT NULL,
	`data` text NOT NULL
);
CREATE INDEX `part_message_id_id_idx` ON `part` (`message_id`,`id`);
CREATE INDEX `part_session_idx` ON `part` (`session_id`);
CREATE TABLE `migration` (
	`id` text PRIMARY KEY,
	`time_completed` integer NOT NULL
);
