-- Số dòng của mọi bảng, để so trước và sau khi khôi phục.
\pset format unaligned
\pset tuples_only on
SELECT format('SELECT %L, count(*) FROM %I.%I', tablename, schemaname, tablename)
FROM pg_tables WHERE schemaname = 'public' ORDER BY tablename \gexec
