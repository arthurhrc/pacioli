package rede

// SalDoPedido é o identificador do pedido nos contratos.
func SalDoPedido(id string) Hash { return Keccak([]byte(id)) }

// EnderecoDeDeposito calcula o endereço do pedido sem consultar a rede, com a
// mesma conta de Fabrica.endereco (CREATE2).
func EnderecoDeDeposito(fabrica Endereco, hashDoDeposito Hash, pedido string) (e Endereco) {
	sal := SalDoPedido(pedido)
	h := Keccak([]byte{0xff}, fabrica[:], sal[:], hashDoDeposito[:])
	copy(e[:], h[12:])
	return
}
