INSERT INTO `migration` (`id`, `time_completed`) VALUES ('20260511000411_data_migration_state', 1797501500000);
INSERT INTO `migration` (`id`, `time_completed`) VALUES ('20261211112203_session_asset', 1797532386387);

INSERT INTO `session_v2` (`id`, `parent_id`, `directory`, `title`, `version`, `agent`, `model`, `time_created`, `time_updated`) VALUES
('ses_main', NULL, '/work/app', 'Main session', '2.0.0', 'build', '{"id":"model-a","providerID":"provider","variant":"default"}', 1797501600000, 1797501609000),
('ses_child', 'ses_main', '/work/app', 'abcdefghijabcdefghijabcdefghijabcdefghijabcdefghijabcdefghijabcdefghijabcdefghijabcdefghijabcdefghijabcdefghijabcdefghijabcdefghijabcdefghijabcdefghijabcdefghijabcdefghijabcdefghijabcdefghijabcdefghijabcdefghijabcdefghij', '2.0.0', 'explore', '{"id":"model-a","providerID":"provider"}', 1797501600100, 1797501601000);

INSERT INTO `session_message` (`id`, `session_id`, `type`, `seq`, `time_created`, `time_updated`, `data`) VALUES
('msg_user1', 'ses_main', 'user', 1, 1797501601000, 1797501601000, '{"time":{"created":1797501601000},"text":"<text>"}'),
('msg_asst1', 'ses_main', 'assistant', 2, 1797501602000, 1797501603000, '{"time":{"created":1797501602000,"firstToken":1797501602100,"streamed":1797501602900,"completed":1797501603000},"agent":"build","model":{"id":"model-a","providerID":"provider","variant":"default"},"finish":"tool-calls","cost":0.01,"tokens":{"input":100,"output":20,"reasoning":4,"cache":{"read":10,"write":5}},"native":{"responseId":"resp-1"}}'),
('msg_asst2', 'ses_main', 'assistant', 3, 1797501603500, 1797501604000, '{"time":{"created":1797501603500,"completed":1797501604000},"agent":"build","model":{"id":"model-a","providerID":"provider"},"finish":"stop","cost":0.005,"tokens":{"input":50,"output":10,"reasoning":1,"cache":{"read":2,"write":0}},"native":{"responseId":"resp-2"}}'),
('msg_user2', 'ses_main', 'user', 4, 1797501604500, 1797501604500, '{"time":{"created":1797501604500},"text":"<text>"}'),
('msg_open', 'ses_main', 'assistant', 5, 1797501605000, 1797501605000, '{"time":{"created":1797501605000},"agent":"build","model":{"id":"model-b","providerID":"provider"},"finish":"stop","cost":0.001,"tokens":{"input":7,"output":3,"reasoning":0,"cache":{"read":0,"write":0}}}');

INSERT INTO `session_part` (`message_id`, `session_id`, `ordinal`, `type`, `call_id`, `time_created`, `time_updated`, `data`) VALUES
('msg_asst1', 'ses_main', 1, 'text', NULL, 1797501602000, 1797501602000, '{"type":"text","text":"<text>"}'),
('msg_asst1', 'ses_main', 2, 'tool', 'call_shell', 1797501602200, 1797501602500, '{"type":"tool","id":"call_shell","name":"shell","executed":false,"state":{"status":"completed","input":{"command":"ls","description":"<text>"},"metadata":{"exit":0}},"time":{"created":1797501602200,"ran":1797501602210,"completed":1797501602500}}'),
('msg_asst1', 'ses_main', 3, 'tool', 'call_sub', 1797501602510, 1797501602700, '{"type":"tool","id":"call_sub","name":"subagent","executed":false,"state":{"status":"completed","input":{"agent":"explore","description":"<text>","prompt":"<text>"},"metadata":{"sessionID":"ses_child","status":"running","truncated":false}},"time":{"created":1797501602510,"ran":1797501602520,"completed":1797501602700}}'),
('msg_asst1', 'ses_main', 4, 'tool', 'call_mcp', 1797501602710, 1797501602750, '{"type":"tool","id":"call_mcp","name":"dev-browser-mcp_browser_snapshot","executed":false,"state":{"status":"completed","input":{"k":"v"},"metadata":{"exit":0}},"time":{"created":1797501602710,"ran":1797501602715,"completed":1797501602750}}'),
('msg_asst1', 'ses_main', 5, 'tool', 'call_err', 1797501602760, 1797501602780, '{"type":"tool","id":"call_err","name":"read","executed":false,"state":{"status":"error","input":{"path":"/work/app/missing.go"},"error":{"type":"tool.execution","message":"<text>"}},"time":{"created":1797501602760,"ran":1797501602765,"completed":1797501602780}}'),
('msg_asst1', 'ses_main', 6, 'tool', 'call_running', 1797501602800, 1797501602800, '{"type":"tool","id":"call_running","name":"shell","executed":false,"state":{"status":"running","input":{"command":"sleep 1"},"metadata":{}},"time":{"created":1797501602800}}'),
('msg_asst2', 'ses_main', 1, 'text', NULL, 1797501603500, 1797501603500, '{"type":"text","text":"<text>"}'),
('msg_open', 'ses_main', 1, 'text', NULL, 1797501605000, 1797501605000, '{"type":"text","text":"<text>"}');
