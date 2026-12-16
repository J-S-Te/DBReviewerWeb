-- 账号有效期：NULL 表示长期有效，固定时间到时由登录/session 校验自动失效。
ALTER TABLE access_accounts ADD COLUMN valid_until timestamptz;
