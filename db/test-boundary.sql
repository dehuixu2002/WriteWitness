DO $$
BEGIN
    IF has_database_privilege('ww_controller','ww_journal','CONNECT') OR has_database_privilege('ww_reviewer','ww_ticket','CONNECT') OR has_database_privilege('ww_gateway','ww_ticket','CONNECT')
       OR has_database_privilege('ww_observer','ww_journal','CONNECT')
       OR has_database_privilege('ww_fixture','ww_journal','CONNECT')
       OR has_database_privilege('ww_background','ww_journal','CONNECT')
       OR has_database_privilege('ww_grader','ww_journal','CONNECT') THEN
        RAISE EXCEPTION 'cross-database connect privilege';
    END IF;
    IF NOT has_database_privilege('ww_controller','ww_ticket','CONNECT') OR NOT has_database_privilege('ww_reviewer','ww_journal','CONNECT') OR NOT has_database_privilege('ww_gateway','ww_journal','CONNECT')
       OR NOT has_database_privilege('ww_fixture','ww_ticket','CONNECT')
       OR NOT has_database_privilege('ww_background','ww_ticket','CONNECT')
       OR NOT has_database_privilege('ww_grader','ww_ticket','CONNECT')
       OR NOT has_database_privilege('ww_observer','ww_ticket','CONNECT') THEN
        RAISE EXCEPTION 'required connect privilege missing';
    END IF;
END $$;
