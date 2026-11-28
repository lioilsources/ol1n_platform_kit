-- +goose Up
-- RÚIAN address points (open data of ČÚZK), public reference data, and the
-- staging table the importer COPYs into. Idempotent: TerraReality's own
-- history created both. Written in system context only.
CREATE EXTENSION IF NOT EXISTS postgis;
CREATE EXTENSION IF NOT EXISTS pg_trgm;
CREATE EXTENSION IF NOT EXISTS unaccent;

CREATE TABLE IF NOT EXISTS ruian_places (
  id                 bigint PRIMARY KEY,       -- kód adresního místa
  municipality_code  int NOT NULL,
  municipality       text NOT NULL,
  district           text,                     -- městský obvod / část (MOMC)
  city_part          text,
  street             text,
  house_number       int NOT NULL,
  house_number_type  text NOT NULL DEFAULT 'cp' CHECK (house_number_type IN ('cp', 'ce')),
  orientation_number int,
  orientation_letter text,
  postal_code        text NOT NULL,
  location           geography(Point, 4326) NOT NULL,
  label              text NOT NULL,            -- formatted single-line address
  search             text NOT NULL             -- lower(unaccent(label)) for trigram search
);
CREATE INDEX IF NOT EXISTS ruian_places_search ON ruian_places USING gin (search gin_trgm_ops);
CREATE INDEX IF NOT EXISTS ruian_places_municipality ON ruian_places (municipality_code);

CREATE UNLOGGED TABLE IF NOT EXISTS ruian_staging (
  id                 bigint NOT NULL,
  municipality_code  int NOT NULL,
  municipality       text NOT NULL,
  district           text,
  city_part          text,
  street             text,
  house_number       int NOT NULL,
  house_number_type  text NOT NULL,
  orientation_number int,
  orientation_letter text,
  postal_code        text NOT NULL,
  sjtsk_y            double precision NOT NULL,
  sjtsk_x            double precision NOT NULL
);

-- +goose Down
SELECT 1;
