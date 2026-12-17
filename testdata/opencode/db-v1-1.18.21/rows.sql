INSERT INTO `migration` (`id`, `time_completed`) VALUES ('20260511000411_data_migration_state', 1797501500000);
INSERT INTO `migration` (`id`, `time_completed`) VALUES ('20261211112203_session_asset', 1797532386387);

INSERT INTO `session` (`id`, `parent_id`, `directory`, `title`, `version`, `agent`, `model`, `time_updated`) VALUES
('ses_v1_main', NULL, '/work/app', 'Main session', '1.18.21', 'build', '{"id":"model-a","providerID":"provider","variant":"default"}', 1797501609000),
('ses_v1_child', 'ses_v1_main', '/work/app', 'abcdefghijabcdefghijabcdefghijabcdefghijabcdefghijabcdefghijabcdefghijabcdefghijabcdefghijabcdefghijabcdefghijabcdefghijabcdefghijabcdefghijabcdefghijabcdefghijabcdefghijabcdefghijabcdefghijabcdefghijabcdefghijabcdefghijabcdefghijabcdefghij', '1.18.21', 'explore', '{"id":"model-a","providerID":"provider"}', 1797501601000);

INSERT INTO `message` (`id`, `session_id`, `time_created`, `time_updated`, `data`) VALUES
('msg_v1_user', 'ses_v1_main', 1797501601000, 1797501601000, '{"role":"user","time":{"created":1797501601000},"agent":"build","model":{"providerID":"provider","modelID":"model-a"}}'),
('msg_v1_asst1', 'ses_v1_main', 1797501602000, 1797501603000, '{"role":"assistant","finish":"tool-calls","cost":0.01,"tokens":{"input":100,"output":20,"reasoning":4,"cache":{"read":10,"write":5}},"modelID":"model-a","time":{"created":1797501602000,"completed":1797501603000}}'),
('msg_v1_asst2', 'ses_v1_main', 1797501603500, 1797501604000, '{"role":"assistant","finish":"stop","cost":0.005,"tokens":{"input":50,"output":10,"reasoning":1,"cache":{"read":2,"write":0}},"modelID":"model-a","time":{"created":1797501603500,"completed":1797501604000}}'),
('msg_v1_user2', 'ses_v1_main', 1797501604500, 1797501604500, '{"role":"user","time":{"created":1797501604500},"agent":"build","model":{"providerID":"provider","modelID":"model-a"}}'),
('msg_v1_open', 'ses_v1_main', 1797501605000, 1797501605000, '{"role":"assistant","finish":"stop","cost":0.001,"tokens":{"input":7,"output":3,"reasoning":0,"cache":{"read":0,"write":0}},"modelID":"model-b","time":{"created":1797501605000}}');

INSERT INTO `part` (`id`, `message_id`, `session_id`, `time_created`, `time_updated`, `data`) VALUES
('prt_v1_u1_01', 'msg_v1_user', 'ses_v1_main', 1797501601000, 1797501601000, '{"type":"text","text":"<text>","time":{"start":1797501601000,"end":1797501601000}}'),
('prt_v1_a1_01', 'msg_v1_asst1', 'ses_v1_main', 1797501602000, 1797501602000, '{"type":"text","text":"<text>","time":{"start":1797501602000,"end":1797501602000}}'),
('prt_v1_a1_02', 'msg_v1_asst1', 'ses_v1_main', 1797501602200, 1797501602500, '{"type":"tool","tool":"bash","callID":"call_v1_bash","state":{"status":"completed","input":{"command":"ls","description":"<text>"},"time":{"start":1797501602200,"end":1797501602500}}}'),
('prt_v1_a1_03', 'msg_v1_asst1', 'ses_v1_main', 1797501602510, 1797501602700, '{"type":"tool","tool":"task","callID":"call_v1_task","state":{"status":"completed","input":{"agent":"explore","task":"<text>"},"time":{"start":1797501602510,"end":1797501602700}}}'),
('prt_v1_a1_04', 'msg_v1_asst1', 'ses_v1_main', 1797501602710, 1797501602750, '{"type":"tool","tool":"dev-browser-mcp_browser_snapshot","callID":"call_v1_mcp","state":{"status":"completed","input":{"k":"v"},"time":{"start":1797501602710,"end":1797501602750}}}'),
('prt_v1_a1_05', 'msg_v1_asst1', 'ses_v1_main', 1797501602760, 1797501602780, '{"type":"tool","tool":"read","callID":"call_v1_err","state":{"status":"error","input":{"filePath":"/work/app/missing.go"},"time":{"start":1797501602760,"end":1797501602780}}}'),
('prt_v1_a1_06', 'msg_v1_asst1', 'ses_v1_main', 1797501602800, 1797501602800, '{"type":"tool","tool":"bash","callID":"call_v1_run","state":{"status":"running","input":{"command":"sleep 1"},"time":{"start":1797501602800}}}'),
('prt_v1_a2_01', 'msg_v1_asst2', 'ses_v1_main', 1797501603500, 1797501603500, '{"type":"text","text":"<text>","time":{"start":1797501603500,"end":1797501603500}}'),
('prt_v1_u2_01', 'msg_v1_user2', 'ses_v1_main', 1797501604500, 1797501604500, '{"type":"text","text":"<text>","time":{"start":1797501604500,"end":1797501604500}}'),
('prt_v1_open_01', 'msg_v1_open', 'ses_v1_main', 1797501605000, 1797501605000, '{"type":"text","text":"<text>","time":{"start":1797501605000,"end":1797501605000}}');
