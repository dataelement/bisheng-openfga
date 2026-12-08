CREATE TABLE OPENFGA_TUPLE (
    store VARCHAR(26) NOT NULL,
    object_type VARCHAR(128) NOT NULL,
    object_id VARCHAR(255) NOT NULL,
    relation VARCHAR(50) NOT NULL,
    _user VARCHAR(512) NOT NULL,
    user_type VARCHAR(7) NOT NULL,
    ulid VARCHAR(26) NOT NULL,
    inserted_at TIMESTAMP NOT NULL,
    condition_name VARCHAR(256),
    condition_context BLOB,
    PRIMARY KEY (store, object_type, object_id, relation, _user)
);
CREATE UNIQUE INDEX OPENFGA_TUPLE_ULID ON OPENFGA_TUPLE (ulid);
CREATE INDEX OPENFGA_REVERSE_LOOKUP ON OPENFGA_TUPLE (store, object_type, relation, _user);
CREATE INDEX OPENFGA_TUPLE_PAGE ON OPENFGA_TUPLE (store, ulid);
CREATE INDEX OPENFGA_OBJECT_PAGE ON OPENFGA_TUPLE (store, object_type, object_id, ulid);
CREATE INDEX OPENFGA_USER_PAGE ON OPENFGA_TUPLE (store, _user, relation, ulid);
CREATE TABLE OPENFGA_CHANGELOG (
    store VARCHAR(26) NOT NULL,
    object_type VARCHAR(128) NOT NULL,
    object_id VARCHAR(255) NOT NULL,
    relation VARCHAR(50) NOT NULL,
    _user VARCHAR(512) NOT NULL,
    condition_name VARCHAR(256),
    condition_context BLOB,
    operation INTEGER NOT NULL,
    ulid VARCHAR(26) NOT NULL,
    inserted_at TIMESTAMP NOT NULL,
    PRIMARY KEY (store, ulid, object_type)
);
CREATE TABLE OPENFGA_AUTHORIZATION_MODEL (
    store VARCHAR(26) NOT NULL,
    authorization_model_id VARCHAR(26) NOT NULL,
    schema_version VARCHAR(5) NOT NULL,
    type VARCHAR(256) NOT NULL,
    type_definition BLOB,
    serialized_protobuf BLOB,
    PRIMARY KEY (store, authorization_model_id, type)
);
CREATE TABLE OPENFGA_ASSERTION (
    store VARCHAR(26) NOT NULL,
    authorization_model_id VARCHAR(26) NOT NULL,
    assertions BLOB,
    PRIMARY KEY (store, authorization_model_id)
);
CREATE TABLE OPENFGA_STORE (
    id VARCHAR(26) NOT NULL,
    name VARCHAR(64) NOT NULL,
    created_at TIMESTAMP NOT NULL,
    updated_at TIMESTAMP NOT NULL,
    deleted_at TIMESTAMP,
    PRIMARY KEY (id)
);
CREATE TABLE OPENFGA_XUGU_VERSION (
    version_id INTEGER PRIMARY KEY
);
