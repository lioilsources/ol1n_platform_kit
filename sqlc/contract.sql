-- The application contract (docs/ADR/0001), for sqlc only: the kit's
-- migrations reference these objects, every application defines them.
CREATE TABLE users (id uuid PRIMARY KEY);
CREATE TABLE organizations (id uuid PRIMARY KEY);
CREATE FUNCTION uuid_v7() RETURNS uuid LANGUAGE sql AS $$ SELECT gen_random_uuid() $$;
CREATE FUNCTION app_current_user() RETURNS uuid LANGUAGE sql AS $$ SELECT NULL::uuid $$;
CREATE FUNCTION app_user_org_ids() RETURNS SETOF uuid LANGUAGE sql AS $$ SELECT NULL::uuid $$;
