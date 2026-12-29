-- Make a local copy of the production database safe to use.
-- Run right after restore-local.sh, BEFORE starting the API:
--   docker compose exec -T db psql -U balade -d balade -v ON_ERROR_STOP=1 < docker/scripts/anonymize-local.sql
--
-- - Every email address becomes <local>.<domain>@demobalade.local
--   (jean@gmail.com -> jean.gmail.com@demobalade.local): no collision, and
--   the original address stays readable. Already rewritten addresses are skipped.
-- - The Stripe credentials of the guides and the Stripe ids of the payments are
--   removed, so that nothing local can reach the real Stripe accounts.
-- - Names, phone numbers and gift voucher codes stay real: keep the copy local.

BEGIN;

CREATE FUNCTION pg_temp.demo_email(value text) RETURNS text
LANGUAGE sql IMMUTABLE AS $$
  SELECT regexp_replace(
    value,
    '([A-Za-z0-9._%+-]+)@(?!demobalade\.local)([A-Za-z0-9.-]+\.[A-Za-z]{2,})',
    '\1.\2@demobalade.local',
    'g')
$$;

-- Every text column whose name contains "email", whatever its table: a table
-- added later is covered without changing this script.
DO $$
DECLARE c record;
BEGIN
  FOR c IN
    SELECT cols.table_name, cols.column_name
      FROM information_schema.columns cols
      JOIN information_schema.tables t USING (table_schema, table_name)
     WHERE cols.table_schema = 'public'
       AND t.table_type = 'BASE TABLE'
       AND cols.data_type IN ('text', 'character varying')
       AND cols.column_name LIKE '%email%'
  LOOP
    EXECUTE format('UPDATE %I SET %I = pg_temp.demo_email(%I)',
                   c.table_name, c.column_name, c.column_name);
  END LOOP;
END
$$;

UPDATE guides SET bio = pg_temp.demo_email(bio);

UPDATE guides SET stripe_account_id     = NULL,
                  stripe_public_key     = NULL,
                  stripe_secret_key     = NULL,
                  stripe_webhook_secret = NULL;

-- stripe_payment_intent_id is NOT NULL and unique: give it a fake, unique value.
UPDATE payments SET stripe_payment_intent_id = 'demo_pi_' || id,
                    stripe_charge_id         = NULL
 WHERE stripe_payment_intent_id NOT LIKE 'demo_pi_%';

COMMIT;
