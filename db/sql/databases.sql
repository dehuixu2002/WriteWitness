CREATE DATABASE ww_journal;
CREATE DATABASE ww_ticket;
REVOKE ALL ON DATABASE ww_journal, ww_ticket FROM PUBLIC;
GRANT CONNECT ON DATABASE ww_journal TO ww_gateway, ww_reviewer;
GRANT CONNECT ON DATABASE ww_ticket TO ww_fixture, ww_observer, ww_grader, ww_controller, ww_background;
