-- 000120_grandfather_plugin_capabilities.sql
-- Secret columns, calling any host, sending email and setting passwords now
-- need an administrator's approval, like ENCRYPTION_KEY (000114). Paca's own
-- plugins that are already installed keep what their manifest asks for so they
-- go on working; any other installed plugin waits for approval.

UPDATE plugins AS p
   SET granted_config_keys = p.granted_config_keys || COALESCE((
       SELECT jsonb_agg(DISTINCT c.capability)
         FROM (
              SELECT 'sensitive_field:' || lower(f) AS capability
                FROM jsonb_array_elements_text(
                     CASE WHEN jsonb_typeof(p.manifest #> '{backend,requestedSensitiveFields}') = 'array'
                          THEN p.manifest #> '{backend,requestedSensitiveFields}' ELSE '[]'::jsonb END) AS f
              UNION ALL
              SELECT 'outbound:*'
                FROM jsonb_array_elements_text(
                     CASE WHEN jsonb_typeof(p.manifest #> '{backend,allowedOutboundDomains}') = 'array'
                          THEN p.manifest #> '{backend,allowedOutboundDomains}' ELSE '[]'::jsonb END) AS d
               WHERE btrim(d) = '*'
              UNION ALL
              SELECT perm
                FROM jsonb_array_elements_text(
                     CASE WHEN jsonb_typeof(p.manifest -> 'permissions') = 'array'
                          THEN p.manifest -> 'permissions' ELSE '[]'::jsonb END) AS perm
               WHERE perm IN ('email.send', 'users.password_set_token.issue')
              ) AS c
       ), '[]'::jsonb)
 WHERE p.name LIKE 'com.paca.%';
