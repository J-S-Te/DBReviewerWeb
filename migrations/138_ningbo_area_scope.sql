-- 宁波监管区划纳入账号与运营单位注册范围；不修改已有数据。
ALTER TABLE access_accounts DROP CONSTRAINT access_accounts_role_scope_check;
ALTER TABLE access_accounts ADD CONSTRAINT access_accounts_role_scope_check CHECK (
    (role_code='ROLE_SYS_ADMIN' AND person_key IS NOT NULL AND area_code IS NULL AND subject_id IS NULL)
    OR (role_code='ROLE_REGULATOR' AND person_key IS NOT NULL AND area_code IS NOT NULL
        AND area_code IN ('330800','330802','330803','330822','330824','330825','330881',
                          '331000','331002','331003','331004','331022','331023','331024',
                          '331081','331082','331083',
                          '330200','330203','330205','330206','330211','330212','330213',
                          '330225','330226','330281','330282') AND subject_id IS NULL)
    OR (role_code IN ('ROLE_ORG_ADMIN','ROLE_OPERATOR') AND person_key IS NULL
        AND area_code IS NULL AND subject_id IS NOT NULL)
);

ALTER TABLE operator_registrations DROP CONSTRAINT operator_registrations_area_code_check;
ALTER TABLE operator_registrations ADD CONSTRAINT operator_registrations_area_code_check
    CHECK (area_code IN ('','330800','330802','330803','330822','330824','330825','330881',
                         '331000','331002','331003','331004','331022','331023','331024',
                         '331081','331082','331083',
                         '330200','330203','330205','330206','330211','330212','330213',
                         '330225','330226','330281','330282'));

ALTER TABLE operator_registrations DROP CONSTRAINT operator_registrations_requested_area_code_check;
ALTER TABLE operator_registrations ADD CONSTRAINT operator_registrations_requested_area_code_check
    CHECK (requested_area_code IN ('','330800','330802','330803','330822','330824','330825','330881',
                                    '330200','330203','330205','330206','330211','330212','330213',
                                    '330225','330226','330281','330282'));
