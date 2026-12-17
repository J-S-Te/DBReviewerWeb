-- 申请人可选范围与已开放的监管区划一致。保留未填写行政归属的历史申请。
ALTER TABLE operator_registrations
    DROP CONSTRAINT operator_registrations_requested_area_code_check,
    ADD CONSTRAINT operator_registrations_requested_area_code_check
    CHECK (requested_area_code IN (
        '',
        '330200','330203','330205','330206','330211','330212','330213','330225','330226','330281','330282',
        '330800','330802','330803','330822','330824','330825','330881',
        '331000','331002','331003','331004','331022','331023','331024','331081','331082','331083'
    ));
