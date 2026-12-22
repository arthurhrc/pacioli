package rede

// SalDoPedido é o identificador do pedido nos contratos.
func SalDoPedido(id string) Hash { return Keccak([]byte(id)) }

// HashDoDeposito é o keccak do código de criação do contrato Deposito. Fica
// fixo aqui para o endereço de pagamento não depender do que um nó responde;
// um teste compara com o contrato.
var HashDoDeposito = Hash{
	0x48, 0xa6, 0x3c, 0x13, 0xd7, 0x89, 0x16, 0x38,
	0x2b, 0x46, 0x23, 0x16, 0x3b, 0x97, 0x57, 0x17,
	0xa8, 0xb9, 0x37, 0x21, 0x67, 0xd7, 0x11, 0x9a,
	0x60, 0xd4, 0xcf, 0xd2, 0xa7, 0x62, 0xff, 0x18,
}

// EnderecoDeDeposito calcula o endereço do pedido sem consultar a rede, com a
// mesma conta de Fabrica.endereco (CREATE2).
func EnderecoDeDeposito(fabrica Endereco, pedido string) (e Endereco) {
	sal := SalDoPedido(pedido)
	h := Keccak([]byte{0xff}, fabrica[:], sal[:], HashDoDeposito[:])
	copy(e[:], h[12:])
	return
}
