CREATE TABLE `session_v2` (
	`id` text PRIMARY KEY,
	`parent_id` text,
	`directory` text NOT NULL,
	`title` text NOT NULL,
	`version` text NOT NULL,
	`agent` text,
	`model` text,
	`time_created` integer NOT NULL,
	`time_updated` integer NOT NULL
);
CREATE TABLE `session_message` (
	`id` text PRIMARY KEY,
	`session_id` text NOT NULL,
	`type` text NOT NULL,
	`seq` integer NOT NULL,
	`time_created` integer NOT NULL,
	`time_updated` integer NOT NULL,
	`data` text NOT NULL
);
CREATE UNIQUE INDEX `session_message_session_seq_idx` ON `session_message` (`session_id`,`seq`);
CREATE TABLE `session_part` (
	`message_id` text NOT NULL,
	`session_id` text NOT NULL,
	`ordinal` integer NOT NULL,
	`type` text NOT NULL,
	`call_id` text,
	`time_created` integer NOT NULL,
	`time_updated` integer NOT NULL,
	`data` text NOT NULL,
	PRIMARY KEY (`message_id`,`ordinal`)
);
CREATE INDEX `session_part_session_idx` ON `session_part` (`session_id`);
CREATE TABLE `migration` (
	`id` text PRIMARY KEY,
	`time_completed` integer NOT NULL
);
