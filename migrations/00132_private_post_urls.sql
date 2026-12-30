-- +goose Up
-- Формат mid и Base64URL совпадает с wireMessage.postURL в адаптере MAX.
UPDATE publication p
SET url = 'https://max.ru/c/' || c.max_chat_id || '/' ||
          translate(encode(decode(right(p.max_message_id, 16), 'hex'), 'base64'), '+/=', '-_')
FROM channel c
WHERE c.id = p.channel_id AND NOT c.is_public AND c.max_chat_id < 0
  AND nullif(p.url, '') IS NULL
  AND p.max_message_id ~ '^mid[.][0-9a-fA-F]{32}$'
  AND lower(substr(p.max_message_id, 5, 16)) = to_hex(c.max_chat_id);

-- В кабинете текст строится из payload при чтении. Доставленные внешние сообщения
-- уже сформированы, повторная отправка не нужна.
UPDATE notification n
SET payload = jsonb_set(n.payload, '{publication_url}', to_jsonb(p.url))
FROM publication p
JOIN channel c ON c.id = p.channel_id
WHERE n.template = 'placement.published' AND n.object_type = 'placement'
  AND n.object_id = p.placement_id::text AND (n.channel = 'cabinet' OR n.status = 'pending')
  AND NOT c.is_public AND p.url LIKE 'https://max.ru/c/%'
  AND nullif(n.payload->>'publication_url', '') IS NULL;

-- +goose Down
-- Ссылки совместимы со старой версией. Не стираем данные публикаций при откате.
SELECT 1;
