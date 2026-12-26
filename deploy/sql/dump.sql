-- Dump và đếm trên CÙNG một snapshot: app vẫn đang ghi, đếm riêng thì hai con số lệch nhau
-- và phép so sau khi khôi phục mất ý nghĩa.
\set ON_ERROR_STOP on
BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY;
SELECT pg_export_snapshot() AS snap \gset
\setenv SNAP :snap
\! pg_dump --format=custom --no-owner --snapshot="$SNAP" --file=/staging/db.dump
\if :SHELL_ERROR
SELECT 1/0 AS pg_dump_that_bai;
\endif
\o /staging/counts.txt
\i /sql/counts.sql
\o
COMMIT;
