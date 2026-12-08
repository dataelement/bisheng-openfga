//go:build linux

package xugusql

import (
	"C"
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"unsafe"
)

type xugusqlConn struct {
	conn    unsafe.Pointer
	invalid bool

	/* xugusqlResult */
	affectedRows int
	insertId     int
}

var _ driver.Validator = (*xugusqlConn)(nil)

func (self *xugusqlConn) IsValid() bool { return !self.invalid }
func (self *xugusqlConn) invalidate()   { self.invalid = true }

func (self *xugusqlConn) get_error() error {

	message := cgo_c_calloc(ERROR_BUFF_SIZE)
	defer func() {
		cgo_c_free(unsafe.Pointer(message))
	}()

	var length C.int
	cgo_xgc_error(&self.conn, message, &length)
	return errors.New(C.GoString(message))
}

func (self *xugusqlConn) BeginTx(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	if self.invalid {
		return nil, driver.ErrBadConn
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if opts.ReadOnly {
		return nil, errors.New("xugu: read-only transactions not supported")
	}
	switch sql.IsolationLevel(opts.Isolation) {
	case sql.LevelDefault:
	case sql.LevelReadCommitted:
		ok, err := self.readCommitted()
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, errors.New("xugu: session is not READ COMMITTED")
		}
	default:
		return nil, errors.New("xugu: unsupported transaction isolation")
	}
	return self.Begin()
}

func (self *xugusqlConn) Begin() (driver.Tx, error) {

	if self.invalid {
		return nil, driver.ErrBadConn
	}
	return beginTransaction(self)
}

func (self *xugusqlConn) Close() error {
	re := cgo_xgc_disconnect(&self.conn)
	if re < 0 {
		return self.get_error()
	}
	return nil
}

func (self *xugusqlConn) Prepare(query string) (driver.Stmt, error) {
	if self.invalid {
		return nil, driver.ErrBadConn
	}

	sql := C.CString(query)
	defer func() {
		cgo_c_free(unsafe.Pointer(sql))
	}()

	switch cgo_xgc_sql_type(sql) {
	case SQL_PROCEDURE:
		return nil, errors.New("Prepare does not support stored procedures")
	case SQL_UNKNOWN:
		return nil, errors.New("Unknown SQL statement type")
	case SQL_CREATE:
		return nil, errors.New("Prepare does not support DDL.")
	}

	stmt := &xugusqlStmt{
		stmt_conn:   self.conn,
		prepared:    false,
		prename:     nil,
		curopend:    false,
		curname:     nil,
		param_count: 0,
		result:      nil,
		mysql:       query,
	}

	if stmt.prename == nil {
		stmt.prename = cgo_c_calloc(PREPARE_NAME_BUFF_SIZE)
	}

	re := cgo_xgc_prepare(&self.conn, sql, stmt.prename)
	if re < 0 {
		return nil, self.get_error()
	}

	stmt.prepared = true

	return stmt, nil
}

func (self *xugusqlConn) Query(query string,
	args []driver.Value) (driver.Rows, error) {
	if self.invalid {
		return nil, driver.ErrBadConn
	}
	sql := C.CString(query)
	defer func() {
		cgo_c_free(unsafe.Pointer(sql))
	}()

	parser := &parse{
		bind_type:   0,
		param_count: 0,
		position:    0,
	}
	defer parser.releaseBindings()

	if len(args) != 0 {

		for pos, param := range args {

			err := parser.assertParamType(param, pos)
			if err != nil {
				return nil, err
			}
		}

		if len(parser.Val) != parser.assertParamCount(query) {
			return nil, errors.New("The number of parameters does not match")
		}

		switch parser.assertBindType(query) {

		case BIND_PARAM_BY_POS:
			for pos, param := range parser.Val {

				if !param.islob {
					re := cgo_xgc_bindparambypos(&self.conn, pos+1, SQL_PARAM_INPUT,
						param.types, unsafe.Pointer(param.value), param.buff, &param.length)
					if re < 0 {
						return nil, self.get_error()
					}
				} else {

					re := cgo_xgc_bindparambypos(&self.conn, pos+1, SQL_PARAM_INPUT,
						param.types, unsafe.Pointer(&param.plob), param.buff, &param.length)
					if re < 0 {
						return nil, self.get_error()
					}
				}

			}

		case BIND_PARAM_BY_NAME:
			parser.assertParamName(query)

			for pos, param := range parser.Val {

				if !param.islob {
					re := cgo_xgc_bindparambyname(&self.conn, parser.param_names[pos], SQL_PARAM_INPUT,
						param.types, unsafe.Pointer(param.value), param.buff, &param.rcode, &param.length)
					if re < 0 {
						return nil, self.get_error()
					}
				} else {

					re := cgo_xgc_bindparambyname(&self.conn, parser.param_names[pos], SQL_PARAM_INPUT,
						param.types, unsafe.Pointer(&param.plob), param.buff, &param.rcode, &param.length)
					if re < 0 {
						return nil, self.get_error()
					}
				}
			}

		}
	}

	rows := &xugusqlRows{
		rows_conn:   self.conn,
		result:      nil,
		lastRowRelt: int(0),
		lastRelt:    int(0),
		prepared:    false,
	}

	var fieldCount, effectCount C.int
	var rowCount C.longlong

	re := cgo_xgc_exec_with_reader(&self.conn, sql, &rows.result,
		&fieldCount, &rowCount, &effectCount)
	if re < 0 {
		return nil, self.get_error()
	}

	return rows, nil
}

func (self *xugusqlConn) Exec(query string,
	args []driver.Value) (driver.Result, error) {
	if self.invalid {
		return nil, driver.ErrBadConn
	}

	sql := C.CString(query)
	defer cgo_c_free(unsafe.Pointer(sql))
	switch cgo_xgc_sql_type(sql) {
	case SQL_SELECT:
		return nil, errors.New("Exec does not support queries")
	case SQL_UNKNOWN:
		return nil, errors.New("Unknown SQL statement type")
	}

	parser := &parse{
		bind_type:   0,
		param_count: 0,
		position:    0,
	}
	defer parser.releaseBindings()

	if len(args) != 0 {
		for pos, param := range args {
			err := parser.assertParamType(param, pos)
			if err != nil {
				return nil, err
			}
		}

		if len(parser.Val) != parser.assertParamCount(query) {
			return nil, errors.New("The number of parameters does not match")
		}

		switch parser.assertBindType(query) {

		case BIND_PARAM_BY_POS:

			for pos, param := range parser.Val {
				if !param.islob {
					re := cgo_xgc_bindparambypos(&self.conn, pos+1, SQL_PARAM_INPUT,
						param.types, unsafe.Pointer(param.value), param.buff, &param.length)
					if re < 0 {
						return nil, self.get_error()
					}
				} else {

					re := cgo_xgc_bindparambypos(&self.conn, pos+1, SQL_PARAM_INPUT,
						param.types, unsafe.Pointer(&param.plob), param.buff, &param.length)
					if re < 0 {
						return nil, self.get_error()
					}
				}

			}

		case BIND_PARAM_BY_NAME:
			parser.assertParamName(query)

			for pos, param := range parser.Val {

				if !param.islob {
					re := cgo_xgc_bindparambyname(&self.conn, parser.param_names[pos], SQL_PARAM_INPUT,
						param.types, unsafe.Pointer(param.value), param.buff, &param.rcode, &param.length)
					if re < 0 {
						return nil, self.get_error()
					}
				} else {

					re := cgo_xgc_bindparambyname(&self.conn, parser.param_names[pos], SQL_PARAM_INPUT,
						param.types, unsafe.Pointer(&param.plob), param.buff, &param.rcode, &param.length)
					if re < 0 {
						return nil, self.get_error()
					}
				}
			}

		}
	}

	self.affectedRows = 0
	self.insertId = 0

	err := self.exec(query)
	if err == nil {
		return &xugusqlResult{
			affectedRows: int64(self.affectedRows),
			insertId:     int64(self.insertId),
		}, nil
	}

	return nil, err
}

func (self *xugusqlConn) exec(query string) error {

	sql := C.CString(query)
	defer func() {
		cgo_c_free(unsafe.Pointer(sql))
	}()

	self.affectedRows = cgo_xgc_execnoquery(&self.conn, sql)
	if self.affectedRows < 0 {
		return self.get_error()
	}

	return nil
}

func (self *xugusqlConn) ExecContext(ctx context.Context,
	query string, args []driver.NamedValue) (driver.Result, error) {

	if err := ctx.Err(); err != nil {
		return nil, err
	}
	Value, err := namedValueToValue(args)
	if err != nil {
		return nil, err
	}

	return self.Exec(query, Value)
}

func (self *xugusqlConn) Ping(ctx context.Context) error {
	if self.invalid {
		return driver.ErrBadConn
	}

	return pingWithCleanup(ctx, func() (func() error, error) {
		query := C.CString("select count(*) from dual;")
		defer cgo_c_free(unsafe.Pointer(query))
		var fieldCount, effectCount C.int
		var rowCount C.longlong
		var result unsafe.Pointer
		rc := cgo_xgc_exec_with_reader(&self.conn, query, &result, &fieldCount, &rowCount, &effectCount)
		var queryErr error
		if rc < 0 {
			queryErr = self.get_error()
		}
		if result == nil {
			return nil, queryErr
		}
		return func() error {
			if cgo_xgc_free_rowset(&result) < 0 {
				self.invalidate()
				return errors.New("xugu: failed to release ping result")
			}
			return nil
		}, queryErr
	})
}

func pingWithCleanup(ctx context.Context, query func() (func() error, error)) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	close, err := query()
	if close != nil {
		err = errors.Join(err, close())
	}
	if err != nil {
		return err
	}
	return ctx.Err()
}
